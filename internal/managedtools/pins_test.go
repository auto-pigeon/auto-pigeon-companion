package managedtools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/managedtools"
)

// installedEricW is a rig with one verified EricW installation and its qbsp.
func installedEricW(t *testing.T) (*rig, *managedtools.Manager, managedtools.InstallRecord, string) {
	t.Helper()
	r := newRig(t)
	r.publishBoth("1.4570", "3031")
	m := r.manager()
	m.Step(context.Background())
	active := tool(m.Status(), managedtools.EricW).Active
	if active == nil {
		t.Fatalf("no installation: %+v", tool(m.Status(), managedtools.EricW))
	}
	return r, m, *active, active.Programs["qbsp"]
}

// forget removes the record of each file's digest, which is what an
// installation made by an earlier Companion looks like.
func forget(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, managedtools.InstallRecordName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	delete(record, "files")
	raw, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// AUCOM #58: an installed file is the one the verified archive listed, or the
// installation is not ready, is not run, and is replaced by a fresh one.
func TestAnInstallationThatIsNotWhatItsArchiveListedIsNotReadyAndIsReplaced(t *testing.T) {
	cases := []struct {
		name  string
		alter func(t *testing.T, dir, qbsp string)
		want  string
	}{
		{name: "a program replaced, still printing the same banner", want: "not the file",
			alter: func(t *testing.T, _, qbsp string) {
				body, err := os.ReadFile(qbsp)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(qbsp, append(body, '\n'), 0o755); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "a library replaced at the same size", want: "not the file",
			alter: func(t *testing.T, dir, _ string) {
				path := filepath.Join(dir, "bin", "libfixture.so.1")
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				body[0] ^= 0x20
				if err := os.WriteFile(path, body, 0o644); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "a library removed", want: "is not there",
			alter: func(t *testing.T, dir, _ string) {
				if err := os.Remove(filepath.Join(dir, "bin", "libfixture.so.1")); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "an installation with no recorded digests", want: "no record of its files",
			alter: func(t *testing.T, dir, _ string) { forget(t, dir) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, m, before, qbsp := installedEricW(t)
			if err := managedtools.VerifyProgram(r.root, qbsp); err != nil {
				t.Fatalf("the installation as unpacked is refused: %v", err)
			}
			c.alter(t, before.Dir, qbsp)

			err := managedtools.VerifyProgram(r.root, qbsp)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("VerifyProgram = %v; want a refusal saying %q", err, c.want)
			}
			view := tool(m.Status(), managedtools.EricW)
			if view.Phase == managedtools.PhaseReady || !strings.Contains(view.Detail, c.want) || view.Repair == "" {
				t.Fatalf("status: phase %q, detail %q, repair %q", view.Phase, view.Detail, view.Repair)
			}

			downloads := archiveDownloads(r.server)
			m.Step(context.Background())
			view = tool(m.Status(), managedtools.EricW)
			if view.Phase != managedtools.PhaseReady || view.Active == nil || view.Active.Dir == before.Dir {
				t.Fatalf("not replaced by a fresh installation: %+v failure %+v", view, view.Failure)
			}
			if got := archiveDownloads(r.server) - downloads; got != 1 {
				t.Fatalf("%d downloads for one replacement", got)
			}
			if err := managedtools.VerifyProgram(r.root, view.Active.Programs["qbsp"]); err != nil {
				t.Fatalf("the replacement is refused: %v", err)
			}
			// The damaged folder is not kept to go back to.
			if _, err := os.Stat(before.Dir); !os.IsNotExist(err) {
				t.Fatalf("the damaged installation is still there: %v", err)
			}
		})
	}
}

// A replacement that cannot be downloaded removes nothing: the folder stays,
// and stays refused.
func TestAReplacementThatFailsKeepsTheOldFolderAndStillRefusesIt(t *testing.T) {
	r, _, before, qbsp := installedEricW(t)
	forget(t, before.Dir)
	m := r.manager(func(o *managedtools.Options) { o.FreeSpace = func(string) int64 { return 1 << 20 } })
	m.Step(context.Background())
	view := tool(m.Status(), managedtools.EricW)
	if view.Failure == nil || view.Phase == managedtools.PhaseReady {
		t.Fatalf("status: %+v", view)
	}
	if _, err := os.Stat(qbsp); err != nil {
		t.Fatalf("the old installation was removed before its replacement arrived: %v", err)
	}
	if err := managedtools.VerifyProgram(r.root, qbsp); err == nil {
		t.Fatal("the unverifiable installation is accepted")
	}
}

// A person's own program is nobody's installation; a program inside the tools
// folder whose record is gone is not one either, and is refused.
func TestOnlyManagedInstallationsAreHeldToTheirList(t *testing.T) {
	r, _, before, qbsp := installedEricW(t)
	own := filepath.Join(t.TempDir(), "qbsp")
	if err := os.WriteFile(own, []byte("my own compiler"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := managedtools.VerifyProgram(r.root, own); err != nil {
		t.Fatalf("a person's own program is refused: %v", err)
	}
	if err := os.Remove(filepath.Join(before.Dir, managedtools.InstallRecordName)); err != nil {
		t.Fatal(err)
	}
	if err := managedtools.VerifyProgram(r.root, qbsp); err == nil {
		t.Fatal("a program in the tools folder with no installation record is accepted")
	}
}
