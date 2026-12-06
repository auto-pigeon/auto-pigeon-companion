package web

import (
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
