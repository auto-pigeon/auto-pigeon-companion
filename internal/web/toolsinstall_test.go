package web

import (
	"os/exec"
	"testing"
)

// NEW_1378 (AUCOM #68): the window that ends a pressed install says the tools
// were installed only when every asked tool is ready. A mixed result names what
// was and was not installed and where Retry is; Retry asks for the failed tool
// only.
func TestTheInstallNoticeNamesWhatWasNotInstalled(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed; the install notice was NOT exercised")
	}
	out, err := exec.Command("node", "testdata/toolsinstall.check.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}
