package device

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileSD(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buffer.jsonl")
	sd, err := OpenSD(path)
	if err != nil || sd.Len() != 0 {
		t.Fatal(sd.Len(), err)
	}
	var hooked int
	sd.onAppend = func([]byte) { hooked++ }
	for _, l := range []string{`{"seq":1}`, `{"seq":2}`, `{"seq":3}`} {
		if err := sd.Append([]byte(l)); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := sd.Peek(2)
	if len(got) != 2 || string(got[0]) != `{"seq":1}` || hooked != 3 {
		t.Fatalf("peek %q hooked %d", got, hooked)
	}
	if err := sd.Drop(2); err != nil || sd.Len() != 1 {
		t.Fatal(sd.Len(), err)
	}
	// a torn line from a power cut mid-write is skipped on reopen
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"seq":4`)
	f.Close()
	sd2, err := OpenSD(path)
	if err != nil || sd2.Len() != 1 {
		t.Fatal(sd2.Len(), err)
	}
	got, _ = sd2.Peek(10)
	if string(got[0]) != `{"seq":3}` {
		t.Fatalf("%q", got)
	}
	if err := sd2.Drop(5); err != nil || sd2.Len() != 0 {
		t.Fatal(sd2.Len(), err)
	}
}

func TestFileFlashAndCreds(t *testing.T) {
	dir := t.TempDir()
	fl := FileFlash{Path: filepath.Join(dir, "flash.json")}
	if b, err := fl.Load(); b != nil || err != nil {
		t.Fatal(b, err)
	}
	if err := fl.Store([]byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if b, _ := fl.Load(); string(b) != `{"v":1}` {
		t.Fatal(string(b))
	}
	if c, err := loadCreds(dir); c != nil || err != nil {
		t.Fatal(c, err)
	}
	if err := saveCreds(dir, Creds{MQTTURL: "tcp://x:1883", MQTTUsername: "sim-001", MQTTPassword: "pw"}); err != nil {
		t.Fatal(err)
	}
	c, err := loadCreds(dir)
	if err != nil || c.MQTTPassword != "pw" {
		t.Fatal(c, err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "creds.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("creds perm %v", st.Mode().Perm())
	}
}
