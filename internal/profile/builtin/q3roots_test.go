package builtin

import (
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// NEW_1012, issue #40: every action of the built-in Quake III compiler that
// reads a game or project folder says the folder must CONTAIN `baseq3`. That is
// what lets readiness, the preview and the run refuse `baseq3` itself in the
// same words — and a fourth action added without it would read "ready" for the
// folder the build then refuses.
func TestEveryQuake3ActionNamesBaseq3ForItsGameAndProjectFolders(t *testing.T) {
	entry, err := Find(Q3Map2AutoPigeon)
	if err != nil {
		t.Fatal(err)
	}
	tool := entry.Profile.(*profile.ToolProfile)
	checked := 0
	for _, action := range tool.Actions {
		for _, ref := range action.Roots {
			if ref.Role != profile.RootGame && ref.Role != profile.RootContent {
				continue
			}
			checked++
			if len(ref.HoldsAny) != 1 || ref.HoldsAny[0] != "baseq3" || !ref.HoldsFolders() {
				t.Errorf("%s %s: holds_any = %v, want [baseq3] read as a folder", action.ID, ref.Role, ref.HoldsAny)
			}
		}
	}
	if checked != 6 {
		t.Errorf("checked %d folder roots, want 6 (compile, vis and light, two each)", checked)
	}
}

// And the Quake II sentence is untouched: its entries are files.
func TestQuake2FolderRootsStillReadAsFiles(t *testing.T) {
	entry, err := Find(EricwAutoPigeonQ2)
	if err != nil {
		t.Skipf("no such built-in: %v", err)
	}
	for _, action := range entry.Profile.(*profile.ToolProfile).Actions {
		for _, ref := range action.Roots {
			if len(ref.HoldsAny) > 0 && ref.HoldsFolders() {
				t.Errorf("%s %s: %v read as folders", action.ID, ref.Role, ref.HoldsAny)
			}
		}
	}
}
