package selfupdate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// denyCreation takes the right to create files and folders in dir from everybody,
// through its access list, and gives it back when the test ends. It is what
// `chmod 0555` is for TestAnUnwritableBundleFolderIsRefused, which cannot run on
// Windows: a mode bit there does not stop a write, an access-control entry does (#29).
// Everyone (S-1-1-0) is named by SID so the entry does not depend on the language of
// the machine; an explicit deny beats the allow entries an administrator holds.
func denyCreation(t *testing.T, dir string) {
	t.Helper()
	const everyone = "*S-1-1-0"
	if out, err := exec.Command("icacls", dir, "/deny", everyone+":(WD,AD)").CombinedOutput(); err != nil {
		t.Skipf("icacls cannot deny creation here (%v): %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("icacls", dir, "/remove:d", everyone).CombinedOutput(); err != nil {
			t.Errorf("giving the folder back: %v: %s", err, out)
		}
	})
	// A capability check, as #25 asks: if the entry is not enforced on this host, say so and
	// skip, rather than fail a product test for a fixture that did not take. BOTH creations are
	// probed. Measured on Windows 11 as an elevated administrator (NEW_1148): the entry stops a
	// file being created but a folder can still be created in the same place, and Apply makes
	// its update folder first, so a half-enforced entry would let the replacement succeed and
	// this test would fail for a reason that is about the fixture and not the product.
	probeFile := filepath.Join(dir, "probe.tmp")
	if f, err := os.Create(probeFile); err == nil {
		f.Close()
		os.Remove(probeFile)
		t.Skip("the access list does not stop file creation on this host")
	}
	probeDir := filepath.Join(dir, "probe-dir")
	if err := os.Mkdir(probeDir, 0o700); err == nil {
		os.Remove(probeDir)
		t.Skip("the access list stops file creation but not folder creation on this host (an elevated administrator), so it cannot make the bundle folder unwritable")
	}
}

// The Windows form of TestAnUnwritableBundleFolderIsRefused: a bundle folder nobody can
// create in refuses the replacement before anything moves, and the old bundle runs.
func TestAnUnwritableBundleFolderIsRefusedByItsAccessList(t *testing.T) {
	r := newRig(t)
	denyCreation(t, r.root)
	if _, err := Apply(context.Background(), r.request); !errors.Is(err, ErrRefused) {
		t.Fatalf("err %v; want a refusal", err)
	}
	r.assertOld(t)
}
