// Package alert stores alarms and applies server-side alarm rules (Wave 2).
// Notifier is the extension point for Telegram/Zalo/SMS in phase 2; phase 1
// delivers alarms only to the UI (WS push).
package alert

import (
	"context"

	"ferti/pkg/protocol"
)

type Alert struct {
	ClusterID *int64
	DeviceID  string
	JobID     string
	Code      string
	Severity  protocol.Severity
	Message   string
}

type Notifier interface {
	Notify(ctx context.Context, a Alert) error
}
