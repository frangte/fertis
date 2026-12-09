package device

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"ferti/internal/sim/hal"
)

// writeAtomic replaces path with data via a temp file + rename (power-loss safe).
func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// FileFlash is hal.Flash on data/{id}/flash.json.
type FileFlash struct{ Path string }

var _ hal.Flash = FileFlash{}

func (f FileFlash) Load() ([]byte, error) {
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func (f FileFlash) Store(data []byte) error { return writeAtomic(f.Path, data, 0o644) }

// FileSD is hal.SDCard on data/{id}/buffer.jsonl. Lines are kept in memory and
// the file is the durable copy: Append appends, Drop rewrites the remainder.
// shortcut: whole buffer in RAM and Drop rewrites the file, fine for hours of outage; switch to a segment file if buffers reach ~100 MB.
type FileSD struct {
	path     string
	mu       sync.Mutex
	lines    [][]byte
	onAppend func(line []byte) // MQTT log hook ("buf" entries)
}

var _ hal.SDCard = (*FileSD)(nil)

func OpenSD(path string) (*FileSD, error) {
	sd := &FileSD{path: path}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return sd, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 && json.Valid(line) {
			sd.lines = append(sd.lines, bytes.Clone(line)) // a torn last line after power loss is skipped
		}
	}
	return sd, sc.Err()
}

func (s *FileSD) Append(line []byte) error {
	line = bytes.TrimSpace(line)
	s.mu.Lock()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, err = f.Write(append(bytes.Clone(line), '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil {
		s.lines = append(s.lines, bytes.Clone(line))
	}
	hook := s.onAppend
	s.mu.Unlock()
	if err == nil && hook != nil {
		hook(line)
	}
	return err
}

func (s *FileSD) Peek(n int) ([][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n = min(n, len(s.lines))
	out := make([][]byte, n)
	copy(out, s.lines[:n])
	return out, nil
}

func (s *FileSD) Drop(n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n = min(n, len(s.lines))
	rest := s.lines[n:]
	var buf bytes.Buffer
	for _, l := range rest {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	if err := writeAtomic(s.path, buf.Bytes(), 0o644); err != nil {
		return err
	}
	s.lines = append([][]byte(nil), rest...)
	return nil
}

func (s *FileSD) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.lines)
}

// Creds is data/{id}/creds.json: the hello response, reused across restarts.
type Creds struct {
	MQTTURL      string `json:"mqtt_url"`
	MQTTUsername string `json:"mqtt_username"`
	MQTTPassword string `json:"mqtt_password"`
	ClaimState   string `json:"claim_state"`
}

func loadCreds(dir string) (*Creds, error) {
	b, err := os.ReadFile(filepath.Join(dir, "creds.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Creds
	if err := json.Unmarshal(b, &c); err != nil || c.MQTTPassword == "" {
		return nil, nil // corrupt → provision again
	}
	return &c, nil
}

func saveCreds(dir string, c Creds) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return writeAtomic(filepath.Join(dir, "creds.json"), b, 0o600) // holds the MQTT password
}
