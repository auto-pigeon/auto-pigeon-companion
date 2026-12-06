package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// NEW_1012, AUCOM issue #3: "A binding made for an older profile digest reads as
// 'needs a folder that has not been chosen yet'".
//
// A folder recorded for one version of a tool document survives an update of
// the document (that is deliberate: where a program and its data are is a fact
// about this machine). But the NEW version may not accept it — Quake III's now
// asks for `baseq3`, for one — or may need a folder the earlier setup never
// chose. Both used to read exactly as they do for a machine nobody ever set up,
// so a person re-picked folders without knowing why.
//
// Five different facts, told apart by the structured `Stale` flag as well as by
// the words:
//
//	chosen for an earlier version, not accepted by this one    missing_game_data, stale
//	chosen for an earlier version, since moved or removed      missing_root, stale
//	a folder the earlier version never needed, this one does   unbound_root, stale
//	never chosen at all                                        unbound_root, not stale
//	the same version, and the folder is not accepted           missing_game_data, not stale
func TestAFolderChosenForAnEarlierVersionIsSaidToBeStaleAndNeverChosenIsNot(t *testing.T) {
	document := func(holds, extraRoot string) profile.Profile {
		t.Helper()
		roots := `{"role": "workspace", "access": "read_write", "purpose": "the job"},
               {"role": "game_root", "access": "read", "holds_any": ["` + holds + `"]}`
		if extraRoot != "" {
			roots += `, {"role": "` + extraRoot + `", "access": "read"}`
		}
		doc, err := profile.Decode([]byte(`{
  "schema_version": "aucom.profile/1.1", "kind": "tool", "id": "aucom.fixture.stale1012", "version": "1.0.0",
  "name": "Stale fixture", "summary": "one action that reads a game folder",
  "publisher": {"name": "Auto-Pigeon"}, "license": {"spdx": "MIT", "name": "MIT"},
  "compatibility": {"companion": {"at_least": "0.1.0"}},
  "tool_version": "1",
  "acquisition": [{"mode": "user_path", "title": "Use your own", "hint": "the folder holding tool"}],
  "platforms": [{"platform": {"os": "linux", "arch": "amd64"}, "status": "supported"},
                {"platform": {"os": "windows", "arch": "amd64"}, "status": "supported"},
                {"platform": {"os": "darwin", "arch": "arm64"}, "status": "supported"}],
  "executables": [{"name": "tool", "title": "Tool", "file": "tool"}],
  "capabilities": [{"id": "fixture.compile", "title": "Compile"}],
  "actions": [
    {"id": "compile", "title": "Compile", "capability": "fixture.compile", "executable": "tool", "args": ["{root.game_root}"],
     "working_dir": {"root": "workspace"}, "roots": [` + roots + `]}
  ]
}`))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	digestOf := func(doc profile.Profile) string {
		t.Helper()
		digest, err := profile.Digest(doc)
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	exe := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	game := t.TempDir()
	if err := os.WriteFile(filepath.Join(game, "first.pak"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	first := document("first.pak", "")             // the version the folder was chosen for
	second := document("second.pak", "")           // accepts a different folder
	third := document("first.pak", "content_root") // needs a folder the first never asked for
	if digestOf(first) == digestOf(second) || digestOf(first) == digestOf(third) {
		t.Fatal("the fixture documents must differ by digest")
	}
	checker := Checker{Platform: profile.Platform{OS: "linux", Arch: "amd64"}}
	check := func(doc profile.Profile, recordedFor string, roots map[string]string) Problems {
		t.Helper()
		local := binding.LocalBinding{
			ProfileID: "aucom.fixture.stale1012", ProfileDigest: recordedFor, Trust: profile.TrustBuiltin,
			Executables: map[string]string{"tool": exe}, Roots: roots,
		}
		return checker.Check(doc, profile.TrustBuiltin, digestOf(doc), local, "compile")
	}
	only := func(problems Problems, fault Fault) *Problem {
		t.Helper()
		var found *Problem
		for i := range problems {
			if problems[i].Fault == fault {
				if found != nil {
					t.Fatalf("two %s problems: %+v", fault, problems)
				}
				found = &problems[i]
			}
		}
		return found
	}

	t.Run("chosen for an earlier version and not accepted by this one", func(t *testing.T) {
		problem := only(check(second, digestOf(first), map[string]string{profile.RootGame: game}), FaultMissingGameData)
		if problem == nil || !problem.Stale {
			t.Fatalf("an earlier version's folder, refused by this one, was not said to be stale: %+v", problem)
		}
		said := problem.Summary + " " + problem.Fix
		for _, want := range []string{"changed since you set it up", "installed game folder", game, "second.pak"} {
			if !strings.Contains(said, want) {
				t.Errorf("the stale folder's refusal does not say %q:\n%s", want, said)
			}
		}
	})
	t.Run("the same version refusing the same folder is not stale", func(t *testing.T) {
		problem := only(check(second, digestOf(second), map[string]string{profile.RootGame: game}), FaultMissingGameData)
		if problem == nil || problem.Stale || strings.Contains(problem.Summary, "changed since") {
			t.Fatalf("a folder this version was set up with and refuses is not an update's doing: %+v", problem)
		}
	})
	t.Run("chosen for an earlier version and since moved or removed", func(t *testing.T) {
		gone := filepath.Join(t.TempDir(), "moved")
		problem := only(check(second, digestOf(first), map[string]string{profile.RootGame: gone}), FaultMissingRoot)
		if problem == nil || !problem.Stale || !strings.Contains(problem.Summary, gone) || !strings.Contains(problem.Summary, "changed since you set it up") {
			t.Fatalf("a stale folder that is gone: %+v", problem)
		}
	})
	t.Run("a folder the earlier version never needed is said so", func(t *testing.T) {
		problem := only(check(third, digestOf(first), map[string]string{profile.RootGame: game}), FaultUnboundRoot)
		if problem == nil || !problem.Stale || !strings.Contains(problem.Summary, "never chose one") {
			t.Fatalf("a newly needed folder: %+v", problem)
		}
	})
	t.Run("a folder never chosen at all is a different case, said the same as before", func(t *testing.T) {
		problem := only(check(third, "", map[string]string{profile.RootGame: game}), FaultUnboundRoot)
		if problem == nil || problem.Stale || strings.Contains(problem.Summary, "changed") || strings.Contains(problem.Summary, "never chose") ||
			!strings.Contains(problem.Summary, "nothing on this machine says where that is") {
			t.Fatalf("an unbound folder: %+v", problem)
		}
		// And the same document with the SAME digest recorded and no folder.
		problem = only(check(third, digestOf(third), map[string]string{profile.RootGame: game}), FaultUnboundRoot)
		if problem == nil || problem.Stale {
			t.Fatalf("an unbound folder on an up-to-date binding: %+v", problem)
		}
	})
	t.Run("a missing program is still named, whatever the digest", func(t *testing.T) {
		local := binding.LocalBinding{
			ProfileID: "aucom.fixture.stale1012", ProfileDigest: digestOf(first), Trust: profile.TrustBuiltin,
			Executables: map[string]string{"tool": filepath.Join(t.TempDir(), "no-such-tool")},
			Roots:       map[string]string{profile.RootGame: game},
		}
		problems := checker.Check(second, profile.TrustBuiltin, digestOf(second), local, "compile")
		if p := only(problems, FaultMissingEngine); p == nil || p.Stale || !strings.Contains(p.Summary, "no-such-tool") {
			t.Fatalf("a program that is not there: %+v", problems)
		}
	})
}
