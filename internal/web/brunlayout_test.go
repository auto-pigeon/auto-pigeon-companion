package web

import (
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
	for _, size := range []string{"1440,900", "1024,600", "390,800"} {
		t.Run(size, func(t *testing.T) {
			previous := buildRunPoll
			buildRunPoll = 20 * time.Millisecond
			t.Cleanup(func() { buildRunPoll = previous })

			m := newMachine(t)
			m.preparePlay(t)
			m.server.runner = &fixtureConverter{}
			m.saveRoom("brunlayout", 4, q1Room("first.wad;second.wad", false), nil)
			m.backend.textures = withheldExport(m, "").build(t)

			first := m.editorBuildRequest(aub.BuildIntentBuild, "quake1", nil)
			m.editorBuildRequest(aub.BuildIntentBuild, "quake1", nil)
			drivePlayPageWith(t, m, browser, size, "brunlayout-"+size, "testdata/brunlayout.js", nil, map[string]any{
				"first_request": first.RequestID, "pipeline_id": "aucom.fixture.pipeline",
			})
		})
	}
}
