package web

import (
	"os/exec"
	"testing"
)

// NEW_1338 (AUCOM #66): the shipped tools.js reads the visible lists again when
// what a build can use changes — a background check of the programs ends, an
// installation is replaced by the same version, an install ends (failed or not)
// — watches a replacement the Companion has decided on for a bounded time, and
// goes back to the slow look once nothing is in motion. The page is stubbed, so
// this is the rule; the real-process lane
// (testdata/realprocess/tools-install-refresh.mjs) is the witness that a real
// Companion and a real browser follow it.
func TestThePageReadsItsListsAgainWhenWhatABuildCanUseChanges(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed; the refresh rules were NOT exercised")
	}
	out, err := exec.Command("node", "testdata/toolsrefresh.check.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}
