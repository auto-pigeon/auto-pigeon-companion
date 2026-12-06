package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/engine"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/job"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile/builtin"
)

// NEW_1012, AUCOM issue #40: "Quake III readiness says ready for a game or
// project folder that is baseq3 itself; the build then stops at Compiling".
//
// NEW_380 made the PREVIEW refuse such a folder (q3vfs.CheckLayout), but what
// Profiles and Build & Run call "ready" is the readiness checker, and a Quake
// III tool document named nothing its folders must hold — so Build was offered
// for a folder the very next step refuses, and an editor's request was spent on
// it. Q2_008 solved the same thing for Quake II with `holds_any`; this is the
// Quake III half, and it must say the SAME sentence the build says.
//
// What each folder means, for both roots (`game_root`, `content_root`):
//
//	the folder that CONTAINS baseq3      accepted
//	baseq3 itself                        refused by name: "choose the folder that CONTAINS baseq3"
//	a folder beside baseq3               refused by name, the same sentence
//	a folder that is not there           missing_root — a different fact, said differently
//	no folder recorded                   unbound_root — a different fact again
func TestAQuake3FolderThatIsBaseq3ItselfIsNotReady(t *testing.T) {
	entry, err := builtin.Find(builtin.Q3Map2AutoPigeon)
	if err != nil {
		t.Fatal(err)
	}
	catalog := job.CatalogEntry{Profile: entry.Profile, Trust: profile.TrustBuiltin, Digest: entry.Digest}
	parent := t.TempDir()
	if err := os.MkdirAll(filepath.Join(parent, "baseq3"), 0o755); err != nil {
		t.Fatal(err)
	}
	beside := filepath.Join(t.TempDir(), "q3content")
	if err := os.MkdirAll(filepath.Join(beside, "textures"), 0o755); err != nil {
		t.Fatal(err)
	}
	itself := filepath.Join(parent, "baseq3")
	gone := filepath.Join(parent, "not-there")

	// What the page and the CLI both read: the readiness of one action.
	readiness := func(game, content string) engine.Problems {
		t.Helper()
		local := binding.LocalBinding{
			ProfileID: builtin.Q3Map2AutoPigeon, ProfileDigest: entry.Digest, Trust: profile.TrustBuiltin,
			Executables: map[string]string{"q3map2": mustExecutable(t)},
			Roots:       map[string]string{},
		}
		if game != "" {
			local.Roots[profile.RootGame] = game
		}
		if content != "" {
			local.Roots[profile.RootContent] = content
		}
		return engine.Checker{Platform: currentPlatform()}.Check(catalog.Profile, catalog.Trust, catalog.Digest, local, "compile")
	}
	layoutFaults := func(problems engine.Problems) (named []string) {
		for _, problem := range problems {
			switch problem.Fault {
			case engine.FaultMissingGameData, engine.FaultMissingRoot, engine.FaultUnboundRoot:
				named = append(named, string(problem.Fault)+": "+problem.Summary+" "+problem.Fix)
			}
		}
		return named
	}
	const sentence = "the folder that CONTAINS baseq3, not baseq3 itself and not a folder beside it"

	t.Run("the folder that contains baseq3 is accepted for both roots", func(t *testing.T) {
		if named := layoutFaults(readiness(parent, parent)); len(named) != 0 {
			t.Fatalf("a folder that contains baseq3 was refused: %v", named)
		}
	})
	for _, c := range []struct {
		name          string
		game, content string
		role          string
	}{
		{"the game folder is baseq3 itself", itself, parent, "game folder"},
		{"the project folder is baseq3 itself", parent, itself, "project folder"},
		{"the project folder is a folder beside it", parent, beside, "project folder"},
	} {
		t.Run(c.name, func(t *testing.T) {
			problems := readiness(c.game, c.content)
			if !problems.Has(engine.FaultMissingGameData) {
				t.Fatalf("%s: readiness did not refuse it: %+v", c.name, problems)
			}
			var said string
			for _, problem := range problems {
				if problem.Fault == engine.FaultMissingGameData {
					said = problem.Summary + " " + problem.Fix
				}
			}
			if !strings.Contains(said, c.role) || !strings.Contains(said, "baseq3") || !strings.Contains(said, sentence) {
				t.Errorf("the refusal must name the folder's role and say %q; it says:\n%s", sentence, said)
			}
		})
	}
	t.Run("a folder that is not there and one never chosen are their own facts", func(t *testing.T) {
		if problems := readiness(parent, gone); !problems.Has(engine.FaultMissingRoot) || problems.Has(engine.FaultMissingGameData) {
			t.Errorf("a folder that is not there: %+v", problems)
		}
		if problems := readiness(parent, ""); !problems.Has(engine.FaultUnboundRoot) || problems.Has(engine.FaultMissingGameData) {
			t.Errorf("a folder never chosen: %+v", problems)
		}
	})
}

// NEW_1012, issue #3, through the API a page reads. A Quake III compiler set up
// for an EARLIER version of its document — the folders were chosen before the
// document asked for `baseq3` — answers on the pipelines list that its folder
// needs choosing again because the profile changed, with the structured `stale`
// flag; the same folder on an up-to-date binding does not say that, and a folder
// never chosen is a different problem again.
func TestAQuake3ToolSetUpForAnEarlierVersionSaysSoOnThePipelinesList(t *testing.T) {
	m := newMachine(t)
	catalog, err := m.server.catalog()
	if err != nil {
		t.Fatal(err)
	}
	entry, err := catalog.Lookup(builtin.Q3Map2AutoPigeon)
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	if err := os.MkdirAll(filepath.Join(parent, "baseq3"), 0o755); err != nil {
		t.Fatal(err)
	}
	itself := filepath.Join(parent, "baseq3")

	record := func(recordedFor string, roots map[string]string) {
		t.Helper()
		set, err := binding.LoadFile(m.bindings)
		if err != nil && !errorsIsNoFile(err) {
			t.Fatal(err)
		}
		if err := set.Put(binding.LocalBinding{
			ProfileID: builtin.Q3Map2AutoPigeon, ProfileVersion: entry.Profile.Metadata().Version, ProfileDigest: recordedFor,
			Trust: entry.Trust, Acquisition: profile.AcquireUserPath,
			Executables: map[string]string{"q3map2": mustExecutable(t)}, Roots: roots,
		}); err != nil {
			t.Fatal(err)
		}
		if err := binding.SaveFile(m.bindings, set); err != nil {
			t.Fatal(err)
		}
	}
	// problems is what the page reads for the Quake III fast preview.
	problems := func() []map[string]any {
		t.Helper()
		status, body := m.call(http.MethodGet, "/api/v1/build/pipelines", nil)
		if status != http.StatusOK {
			t.Fatalf("pipelines = %d: %v", status, body["error"])
		}
		for _, item := range body["items"].([]any) {
			row := item.(map[string]any)
			if row["id"] != builtin.Q3FastPreview {
				continue
			}
			var out []map[string]any
			for _, raw := range row["readiness"].(map[string]any)["problems"].([]any) {
				out = append(out, raw.(map[string]any))
			}
			return out
		}
		t.Fatal("the Quake III fast preview is not listed")
		return nil
	}
	pick := func(list []map[string]any, fault string) map[string]any {
		for _, problem := range list {
			if problem["fault"] == fault {
				return problem
			}
		}
		return nil
	}

	// Chosen for an earlier version: baseq3 itself, which that version accepted.
	record("sha256:"+strings.Repeat("0", 64), map[string]string{profile.RootGame: parent, profile.RootContent: itself})
	stale := pick(problems(), "missing_game_data")
	if stale == nil || stale["stale"] != true {
		t.Fatalf("a folder chosen for an earlier version was not said to be stale: %v", stale)
	}
	said := stale["detail"].(string) + " " + stale["fix"].(string)
	for _, want := range []string{"changed since you set it up", "project folder", "CONTAINS baseq3"} {
		if !strings.Contains(said, want) {
			t.Errorf("the stale folder's problem does not say %q:\n%s", want, said)
		}
	}

	// The same folder, set up for THIS version: refused, and not said to be stale.
	record(entry.Digest, map[string]string{profile.RootGame: parent, profile.RootContent: itself})
	current := pick(problems(), "missing_game_data")
	if current == nil || current["stale"] == true || strings.Contains(current["detail"].(string), "changed since") {
		t.Fatalf("a folder set up for this version was described as stale: %v", current)
	}

	// Never chosen: its own fault, not stale, and the old wording.
	record(entry.Digest, map[string]string{profile.RootGame: parent})
	unbound := pick(problems(), "unbound_root")
	if unbound == nil || unbound["stale"] == true || !strings.Contains(unbound["detail"].(string), "nothing on this machine says where that is") {
		t.Fatalf("a folder never chosen: %v", unbound)
	}
}
