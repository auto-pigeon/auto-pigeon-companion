package web

import (
	"strings"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/aub"
)

// NEW_1012, issue #50: "Build & Run: the primary action can scroll out of view
// in the two-column layout".
//
// Measured in a real browser, in the real page against the real server, with
// two editor requests on their own cards and the run options open, at the three
// window sizes the issue names: 1440×900 and 1024×600 (two columns) and 390
// wide (one column, in the same reading order). testdata/brunlayout.js is the
// driver and logs where the primary stood at every scroll position.
//
// Before the change the primary sat at the end of the right-hand column inside
// a `position: sticky; top: 1rem` panel whose containing block ended just below
// it: no travel for a top-sticky element, and below the fold whenever the column
// was taller than the window.
func TestBuildAndRunPrimaryActionStaysReachableInBothLayouts(t *testing.T) {
	browser := findBrowser(t)
	if browser == "" {
		t.Skip("no Chrome-family browser on this machine; set AUCOM_TEST_BROWSER to name one")
	}
	// 500 is the narrowest window headless Chrome makes; it is on the same
	// `max-width: 60rem` rules as a phone. The 390 CSS-pixel measurement is the
	// real-process witness in the handoff (Emulation.setDeviceMetricsOverride).
	for _, mode := range []string{"build_run", "leak", "build"} {
		for _, size := range []string{"1440,900", "1024,600", "500,800"} {
			t.Run(mode+"/"+size, func(t *testing.T) {
				previous := buildRunPoll
				buildRunPoll = 20 * time.Millisecond
				t.Cleanup(func() { buildRunPoll = previous })

				m := newMachine(t)
				m.preparePlay(t)
				m.server.runner = &fixtureConverter{}
				m.saveRoom("brunlayout", 4, q1Room("first.wad;second.wad", false), nil)
				m.backend.textures = withheldExport(m, "").build(t)

				var first aub.BuildRequestLink
				switch mode {
				case "build_run":
					first = m.editorBuildRequest(aub.BuildIntentBuild, "quake1", nil)
					m.editorBuildRequest(aub.BuildIntentBuild, "quake1", nil)
				case "leak":
					m.receiveLeakLink(strings.Repeat("c", 32), "quake1")
				}
				drivePlayPageWith(t, m, browser, size, "brunlayout-"+mode+"-"+strings.ReplaceAll(size, ",", "x"),
					"testdata/brunlayout.js", nil, map[string]any{"mode": mode, "first_request": first.RequestID})
			})
		}
	}
}

// An editor's request can open before the page has been told who is signed in:
// its watch starts with the script, /api/status is asked after the settings. The
// form read that as signed out, turned to a local file and dismissed the
// request (#59).
func TestAnEditorRequestOpenedBeforeTheSignInStateArrivesIsKept(t *testing.T) {
	browser := findBrowser(t)
	if browser == "" {
		t.Skip("no Chrome-family browser on this machine; set AUCOM_TEST_BROWSER to name one")
	}
	previous := buildRunPoll
	buildRunPoll = 20 * time.Millisecond
	t.Cleanup(func() { buildRunPoll = previous })

	m := newMachine(t)
	m.preparePlay(t)
	m.server.runner = &fixtureConverter{}
	m.saveRoom("brunlayout", 4, q1Room("first.wad;second.wad", false), nil)
	m.backend.textures = withheldExport(m, "").build(t)
	first := m.editorBuildRequest(aub.BuildIntentBuild, "quake1", nil)
	m.statusDelay = 3 * time.Second
	drivePlayPageWith(t, m, browser, "1440,900", "status-late", "testdata/brunlayout.js", nil,
		map[string]any{"mode": "build_run", "first_request": first.RequestID})
}
