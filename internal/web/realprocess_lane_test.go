package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// NEW_1298 (AUCOM #53): the real-process lane is not run by `go test`, but
// what it stands on is checked here, so a rename or a removed hook fails a
// test instead of a lane nobody ran. It reads files only: it starts no
// server, no browser and no program.
func TestTheRealProcessPackageLaneStillStandsOnWhatItNames(t *testing.T) {
	lane, err := os.ReadFile(filepath.Join("testdata", "realprocess", "package-rebind.mjs"))
	if err != nil {
		t.Fatalf("the lane the quake3-package module names is missing: %v", err)
	}
	text := string(lane)
	// What the lane drives, by id: if the page stops having one, the lane would
	// time out waiting rather than say which.
	page, err := os.ReadFile(filepath.Join("assets", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{
		"q3pkg-panel", "q3pkg-create", "q3pkg-step-install", "q3pkg-engine", "q3pkg-into", "q3pkg-engine-note",
		"q3pkg-install", "q3pkg-install-preview", "q3pkg-install-out", "q3pkg-install-message", "q3pkg-created",
		"q3pkg-plan-message", "build-history",
	} {
		if !strings.Contains(text, id) {
			t.Errorf("the lane no longer names #%s", id)
		}
		if !strings.Contains(string(page), `id="`+id+`"`) {
			t.Errorf("the page has no #%s, which the lane drives", id)
		}
	}
	// The listeners the lane is the real-process witness for, and the module that says how to run it.
	script, err := os.ReadFile(filepath.Join("assets", "q3package.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, listener := range []string{`window.addEventListener("focus", rereadEngines)`, `document.addEventListener("visibilitychange", rereadEngines)`} {
		if !strings.Contains(string(script), listener) {
			t.Errorf("q3package.js lost %q, which the lane's red control removes on purpose", listener)
		}
	}
	module, err := os.ReadFile(filepath.Join("..", "..", "docs", "agent", "aucom.quake3-package.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(module), "internal/web/testdata/realprocess/package-rebind.mjs") {
		t.Error("docs/agent/aucom.quake3-package.md no longer says where the real-process lane is")
	}
}
