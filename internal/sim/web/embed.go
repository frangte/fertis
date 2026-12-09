// Package web holds the simulator hub UI (plain HTML/CSS/ES modules, three.js
// vendored). The hub serves FS at "/"; /api/* and /ws come from internal/sim/hub.
package web

import "embed"

//go:embed index.html css js vendor
var FS embed.FS
