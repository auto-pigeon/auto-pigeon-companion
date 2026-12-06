package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Q2_008: `holds_any` on a root is a short list of relative paths, refused on
// the workspace and refused when it could reach outside the folder.
func TestHoldsAnyIsValidatedAsRelativePathsInsideTheRoot(t *testing.T) {
	base := decodeFixture(t, "community/user-q1-toolchain.tool.json").(*ToolProfile)
	for _, c := range []struct {
		name    string
		role    string
		holds   []string
		refused string
	}{
		{"relative paths are fine", RootGame, []string{"pak0.pak", "pics/colormap.pcx"}, ""},
		{"an absolute path", RootGame, []string{"/etc/passwd"}, "relative path"},
		{"a parent step", RootGame, []string{"../baseq2/pak0.pak"}, "relative path"},
		{"a backslash", RootGame, []string{`pics\colormap.pcx`}, "relative path"},
		{"an empty entry", RootGame, []string{""}, "empty"},
		{"on the workspace", RootWorkspace, []string{"pak0.pak"}, "workspace"},
		{"too many", RootGame, []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, "at most 8"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tree, err := json.Marshal(base)
			if err != nil {
				t.Fatal(err)
			}
			var document map[string]any
			if err := json.Unmarshal(tree, &document); err != nil {
				t.Fatal(err)
			}
			action := document["actions"].([]any)[0].(map[string]any)
			action["roots"] = []any{
				map[string]any{"role": RootWorkspace, "access": "read_write", "purpose": "the job's own folder"},
				map[string]any{"role": c.role, "access": "read", "holds_any": c.holds},
			}
			if c.role == RootWorkspace {
				action["roots"] = []any{map[string]any{"role": RootWorkspace, "access": "read_write", "purpose": "the job's own folder", "holds_any": c.holds}}
			}
			data, _ := json.Marshal(document)
			_, err = Decode(data)
			switch {
			case c.refused == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
				t.Fatalf("got %v, want a refusal mentioning %q", err, c.refused)
			}
		})
	}
}

func TestHoldsAnyIsAnsweredByTheFolderItself(t *testing.T) {
	dir := t.TempDir()
	ref := RootRef{Role: RootGame, Access: AccessRead, HoldsAny: []string{"pak0.pak", "pics/colormap.pcx"}}
	stat := func(p string) error { _, err := os.Stat(p); return err }
	if _, holds := ref.Holds(dir, stat); holds {
		t.Fatal("an empty folder holds the game")
	}
	if err := os.MkdirAll(filepath.Join(dir, "pics"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pics", "colormap.pcx"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if found, holds := ref.Holds(dir, stat); !holds || found != "pics/colormap.pcx" {
		t.Fatalf("holds %q %v", found, holds)
	}
	if _, holds := (RootRef{Role: RootGame}).Holds(filepath.Join(dir, "nowhere"), stat); !holds {
		t.Fatal("a root that names nothing must hold what it needs")
	}
}

// NEW_1012, issue #40: a name with no extension is a folder the root must
// CONTAIN, and the refusal says so in the Quake III build's own words. A file
// name keeps the sentence Quake II has always had: its mistake is the opposite.
func TestHoldsChoiceSaysWhichFolderForAFolderAndForAFile(t *testing.T) {
	folder := RootRef{Role: RootContent, Access: AccessRead, HoldsAny: []string{"baseq3"}}
	if !folder.HoldsFolders() {
		t.Fatal("baseq3 was read as a file")
	}
	if got, want := folder.HoldsChoice(), "choose the folder that CONTAINS baseq3, not baseq3 itself and not a folder beside it"; got != want {
		t.Errorf("a folder name: %q, want %q", got, want)
	}
	file := RootRef{Role: RootGame, Access: AccessRead, HoldsAny: []string{"pak0.pak", "pics/colormap.pcx"}}
	if file.HoldsFolders() {
		t.Fatal("a game's files were read as folders")
	}
	if got, want := file.HoldsChoice(), "choose the folder that holds pak0.pak or pics/colormap.pcx itself — not the folder above it"; got != want {
		t.Errorf("a file name: %q, want %q", got, want)
	}
	// One file among folder names is a file: the sentence must not promise a
	// folder it cannot check for.
	if (RootRef{HoldsAny: []string{"baseq3", "pak0.pk3"}}).HoldsFolders() {
		t.Error("a list with a file in it was read as folders")
	}
	if (RootRef{}).HoldsFolders() {
		t.Error("a root that names nothing was read as folders")
	}
}

// The same question on a path the way a Windows person has it — spaces, a drive
// — with the filesystem injected, so the answer is the one `baseq3` under THAT
// folder gives on whichever platform this runs: `Holds` joins with the
// platform's own separator and the entries are written with forward slashes.
func TestAFolderNameIsLookedForInsideTheBoundFolderWhateverItsPath(t *testing.T) {
	ref := RootRef{Role: RootContent, Access: AccessRead, HoldsAny: []string{"baseq3"}}
	for _, root := range []string{
		`C:\Games\Quake III Arena`,
		`/home/me/Games/Quake III Arena`,
		`/home/me/Games/Quake III Arena/baseq3`,
	} {
		asked := []string{}
		stat := func(p string) error {
			asked = append(asked, p)
			if p == filepath.Join(`C:\Games\Quake III Arena`, "baseq3") || p == filepath.Join(`/home/me/Games/Quake III Arena`, "baseq3") {
				return nil
			}
			return os.ErrNotExist
		}
		_, holds := ref.Holds(root, stat)
		parent := root != `/home/me/Games/Quake III Arena/baseq3`
		if holds != parent {
			t.Errorf("%s: holds = %v, want %v (asked %v)", root, holds, parent, asked)
		}
		if len(asked) != 1 || asked[0] != filepath.Join(root, "baseq3") {
			t.Errorf("%s: looked at %v, want only %s", root, asked, filepath.Join(root, "baseq3"))
		}
	}
}
