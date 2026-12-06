package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// NEW_992, issue #2: the Package → Install page names the folder Install will
// write to, also when the engine was bound to another one while the page was
// open. testdata/q3package.check.mjs runs the SHIPPED q3package.js against a
// page it stubs, for Quake III and Quake II, and re-binds under it.
//
// The second half is the control that makes the first one mean something: the
// same check, on the file with the page's re-reading taken out — the page as
// it was in `0cf4e42`, which showed what it had been given — must FAIL. A
// check that passes both is not a check of the fix.
func TestThePackagePageNamesTheFolderAnInstallWritesToAfterAReBind(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed; the Package page was NOT exercised")
	}
	out, err := exec.Command("node", "testdata/q3package.check.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)

	shipped, err := os.ReadFile("assets/q3package.js")
	if err != nil {
		t.Fatal(err)
	}
	mutated := string(shipped)
	for _, removed := range []string{
		// Back in the window, or shown again: read the engine again.
		`window.addEventListener("focus", rereadEngines);`,
		`document.addEventListener("visibilitychange", rereadEngines);`,
		// Install reads the binding again before anything is written.
		"const before = state.shownRoot;\n      await refreshEngines();",
	} {
		if strings.Count(mutated, removed) != 1 {
			t.Fatalf("the negative control no longer applies: %q is not in q3package.js exactly once; update this test with the page", removed)
		}
	}
	mutated = strings.Replace(mutated, `window.addEventListener("focus", rereadEngines);`, "", 1)
	mutated = strings.Replace(mutated, `document.addEventListener("visibilitychange", rereadEngines);`, "", 1)
	mutated = strings.Replace(mutated, "const before = state.shownRoot;\n      await refreshEngines();", "const before = state.shownRoot;", 1)
	control := filepath.Join(t.TempDir(), "q3package.without-reread.js")
	if err := os.WriteFile(control, []byte(mutated), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = exec.Command("node", "testdata/q3package.check.mjs", control).CombinedOutput()
	if err == nil {
		t.Fatalf("the check passed a page that never reads the engine again; it proves nothing:\n%s", out)
	}
	if !strings.Contains(string(out), "NEW folder") && !strings.Contains(string(out), "asks the server") {
		t.Fatalf("the control failed, but not for the defect — a different fault:\n%s", out)
	}
	t.Logf("negative control fails as it should: %s", strings.SplitN(string(out), "\n", 2)[0])
}
