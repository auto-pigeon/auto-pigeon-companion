package managedtools_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/managedtools"
)

// AUCOM #67 (NEW_1379). A copy recognises the toolchains in its own
// build-tools: with no user state, and after another copy took over.

// copyOf is one unpacked copy: its own build-tools, the shared per-user state.
func (r *rig) copyOf(root, state string, change ...func(*managedtools.Options)) *managedtools.Manager {
	return r.manager(append([]func(*managedtools.Options){func(o *managedtools.Options) {
		o.ToolsRoot, o.ImplicitRoot, o.AskFirst, o.StatePath = root, true, true, state
	}}, change...)...)
}

// install is a person pressing Install in that copy.
func install(t *testing.T, m *managedtools.Manager) {
	t.Helper()
	if err := m.ApproveInstall([]managedtools.ToolID{managedtools.EricW, managedtools.Q3Map2}); err != nil {
		t.Fatal(err)
	}
	m.Step(context.Background())
	for _, id := range []managedtools.ToolID{managedtools.EricW, managedtools.Q3Map2} {
		if tool(m.Status(), id).Active == nil {
			t.Fatalf("%s was not installed: %+v", id, tool(m.Status(), id))
		}
	}
}

func snapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// The cross-process registry is not installation state.
		if entry.Name() == ".in-use" {
			return filepath.SkipDir
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			b.WriteString(path + " " + info.ModTime().String() + "\n")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func requireUsed(t *testing.T, m *managedtools.Manager, root string) {
	t.Helper()
	for _, id := range []managedtools.ToolID{managedtools.EricW, managedtools.Q3Map2} {
		view := tool(m.Status(), id)
		if view.Active == nil || !strings.HasPrefix(view.Active.Dir, root) || view.AwaitingInstall || view.Repair != "" {
			t.Fatalf("%s: want the installation in %s in use, got %+v", id, root, view)
		}
	}
}

func TestEachCopyUsesItsOwnToolsWithNoStateAndAfterTheOtherCopy(t *testing.T) {
	r := newRig(t)
	r.publishBoth("1.4566", "2.5.17n-ap.3031")
	dir := t.TempDir()
	a, b := filepath.Join(dir, "copy A", "build-tools"), filepath.Join(dir, "copy B", "build-tools")
	shared := filepath.Join(dir, "config", managedtools.StateFileName)
	install(t, r.copyOf(a, shared))
	install(t, r.copyOf(b, filepath.Join(dir, "other", managedtools.StateFileName)))
	downloads := archiveDownloads(r.server)

	// No user state at all: nothing is asked and nothing is checked first.
	fresh := filepath.Join(dir, "fresh", managedtools.StateFileName)
	m := r.copyOf(a, fresh)
	m.ApplyAtStart()
	requireUsed(t, m, a)

	// The state now names copy A. Copy B uses its own, then A its own again,
	// and neither writes into the other's folder.
	for _, turn := range []struct{ own, other string }{{b, a}, {a, b}} {
		before := snapshot(t, turn.other)
		m := r.copyOf(turn.own, fresh)
		m.ApplyAtStart()
		requireUsed(t, m, turn.own)
		r.clock.Advance(2 * 60 * 60 * 1e9)
		m.Step(context.Background())
		requireUsed(t, m, turn.own)
		if after := snapshot(t, turn.other); after != before {
			t.Errorf("the other copy's folder changed:\nbefore\n%s\nafter\n%s", before, after)
		}
	}
	if got := archiveDownloads(r.server); got != downloads {
		t.Errorf("%d archives were downloaded again", got-downloads)
	}
}

func TestOnlyAnInstallationThatPassesEveryCheckIsUsed(t *testing.T) {
	r := newRig(t)
	r.publishBoth("1.4566", "2.5.17n-ap.3031")
	ericwProgram := func(m *managedtools.Manager) (string, string) {
		record := tool(m.Status(), managedtools.EricW).Active
		return record.Dir, record.Programs["qbsp"]
	}
	for name, spoil := range map[string]func(t *testing.T, root, dir, program string) string{
		"a changed program": func(t *testing.T, root, _, program string) string {
			f, err := os.OpenFile(program, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := f.WriteString("\n# changed\n"); err != nil {
				t.Fatal(err)
			}
			return root
		},
		"a missing program": func(t *testing.T, root, _, program string) string {
			if err := os.Remove(program); err != nil {
				t.Fatal(err)
			}
			return root
		},
		"no record": func(t *testing.T, root, dir, _ string) string {
			if err := os.Remove(filepath.Join(dir, managedtools.InstallRecordName)); err != nil {
				t.Fatal(err)
			}
			return root
		},
		// The record names the path the copy had when it installed.
		"a folder moved from another copy": func(t *testing.T, root, _, _ string) string {
			moved := root + " moved"
			if err := os.Rename(root, moved); err != nil {
				t.Fatal(err)
			}
			return moved
		},
		"a release older than the baseline": func(t *testing.T, root, dir, _ string) string {
			path := filepath.Join(dir, managedtools.InstallRecordName)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(raw), `"version": "1.4566"`, `"version": "1.4000"`)), 0o644); err != nil {
				t.Fatal(err)
			}
			return root
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "build-tools")
			first := r.copyOf(root, filepath.Join(dir, "first", managedtools.StateFileName))
			install(t, first)
			installation, program := ericwProgram(first)
			root = spoil(t, root, installation, program)
			m := r.copyOf(root, filepath.Join(dir, "fresh", managedtools.StateFileName))
			m.ApplyAtStart()
			if view := tool(m.Status(), managedtools.EricW); view.Active != nil || !view.AwaitingInstall && view.Phase != managedtools.PhaseNotChecked {
				t.Fatalf("EricW was taken into use: %+v", view)
			}
			if name != "a folder moved from another copy" {
				// The other toolchain is judged on its own.
				if view := tool(m.Status(), managedtools.Q3Map2); view.Active == nil {
					t.Fatalf("q3map2 is valid and was not used: %+v", view)
				}
			}
		})
	}
}

func TestProgramsThatDoNotAnswerAsRecordedAreNotUsedAndTheFolderIsKept(t *testing.T) {
	r := newRig(t)
	r.publishBoth("1.4566", "2.5.17n-ap.3031")
	dir := t.TempDir()
	root := filepath.Join(dir, "build-tools")
	install(t, r.copyOf(root, filepath.Join(dir, "first", managedtools.StateFileName)))
	before := snapshot(t, root)
	r.host.verifyErr = errors.New("qbsp: does not run")
	m := r.copyOf(root, filepath.Join(dir, "fresh", managedtools.StateFileName))
	m.ApplyAtStart()
	if view := tool(m.Status(), managedtools.EricW); view.Active != nil {
		t.Fatalf("taken into use: %+v", view)
	}
	if snapshot(t, root) != before {
		t.Error("the folder was changed")
	}
}

func TestAChosenFolderIsNotSearchedAndAnOfflineStartStillRecognisesItsOwn(t *testing.T) {
	r := newRig(t)
	r.publishBoth("1.4566", "2.5.17n-ap.3031")
	dir := t.TempDir()
	root := filepath.Join(dir, "build-tools")
	install(t, r.copyOf(root, filepath.Join(dir, "first", managedtools.StateFileName)))

	chosen := r.copyOf(root, filepath.Join(dir, "chosen", managedtools.StateFileName),
		func(o *managedtools.Options) { o.ImplicitRoot = false })
	chosen.ApplyAtStart()
	if view := tool(chosen.Status(), managedtools.EricW); view.Active != nil {
		t.Fatalf("a chosen folder was searched: %+v", view)
	}

	offline := r.copyOf(root, filepath.Join(dir, "offline", managedtools.StateFileName),
		func(o *managedtools.Options) { o.Disabled = true })
	offline.ApplyAtStart()
	requireUsed(t, offline, root)
}

// Recognising what is there is not a "yes" to a later download.
func TestRecognisingAnInstallationApprovesNoDownload(t *testing.T) {
	r := newRig(t)
	r.publishBoth("1.4566", "2.5.17n-ap.3031")
	dir := t.TempDir()
	root := filepath.Join(dir, "build-tools")
	install(t, r.copyOf(root, filepath.Join(dir, "first", managedtools.StateFileName)))
	m := r.copyOf(root, filepath.Join(dir, "fresh", managedtools.StateFileName))
	m.ApplyAtStart()
	active := tool(m.Status(), managedtools.EricW).Active
	downloads := archiveDownloads(r.server)
	if err := os.RemoveAll(active.Dir); err != nil {
		t.Fatal(err)
	}
	m.Step(context.Background())
	if view := tool(m.Status(), managedtools.EricW); !view.AwaitingInstall || archiveDownloads(r.server) != downloads {
		t.Fatalf("a deleted recognised installation was downloaded unasked: %+v", view)
	}
}
