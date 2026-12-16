// Package locales embeds the Vietnamese UI strings so server-side channels (Telegram)
// use the same alarm wording as the web app.
package locales

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed vi.json
var viJSON []byte

var vi = sync.OnceValue(func() (m struct {
	Alarm, Reason, Severity map[string]string
}) {
	_ = json.Unmarshal(viJSON, &m) // keys the struct does not name are ignored; a bad file just yields raw codes
	return
})

// AlarmLabel mirrors web/src/format.ts codeLabel: alarm.<code>, then reason.<code>, then the raw code.
func AlarmLabel(code string) string {
	if s := vi().Alarm[code]; s != "" {
		return s
	}
	if s := vi().Reason[code]; s != "" {
		return s
	}
	return code
}

// SeverityLabel returns severity.<sev>, or sev itself when unknown.
func SeverityLabel(sev string) string {
	if s := vi().Severity[sev]; s != "" {
		return s
	}
	return sev
}
