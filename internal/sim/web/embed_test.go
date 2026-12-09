package web

import (
	"io/fs"
	"testing"
)

// The hub serves FS at "/"; the import map and module graph need these paths.
func TestEmbeddedAssets(t *testing.T) {
	for _, p := range []string{
		"index.html", "css/app.css", "js/main.js", "js/scene.js", "js/annotations.js", "js/panels.js",
		"js/transport.js", "js/mock.js", "js/i18n.js",
		"vendor/three/three.module.js", "vendor/three/three.core.js",
		"vendor/three/addons/OrbitControls.js", "vendor/three/addons/CSS2DRenderer.js", "vendor/three/LICENSE",
	} {
		if _, err := fs.Stat(FS, p); err != nil {
			t.Errorf("missing embedded %s: %v", p, err)
		}
	}
}
