package cli

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/engine"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile/builtin"
)

// NEW_1012, issue #40, the meaning of a Quake III game or project folder.
//
// Four places answer "is this folder usable?" — what readiness says (Build is
// offered or it is not), the preview, the run, and, for a valid folder, the
// command line the compiler is actually started with. They must agree, because
// the cost of a disagreement is an editor's request spent on a build that stops
// at Compiling.
//
// For each folder this asserts every one of them, and that the user's own
// folders are byte-for-byte what they were: a refusal wrote nothing there, and
// even a successful build only ever READ them.
func TestAQuake3FolderMeansTheSameToReadinessPreviewRunAndTheCompiler(t *testing.T) {
	const sentence = "the folder that CONTAINS baseq3, not baseq3 itself and not a folder beside it"

	type folders struct {
		game, content string
	}
	// A game folder holding baseq3 with a PK3 stand-in, and a project folder
	// holding baseq3 with a texture and a shader (q3Content), the first inside
	// a path with spaces — a Windows install's usual shape.
	layout := func(t *testing.T) (parent, project string, spaced string) {
		t.Helper()
		project, _ = q3Content(t)
		parent = filepath.Join(t.TempDir(), "Quake III Arena")
		if err := os.MkdirAll(filepath.Join(parent, "baseq3"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeStandInPK3(t, filepath.Join(parent, "baseq3", "pak0.pk3"))
		return parent, project, parent
	}

	type outcome struct {
		name    string
		pick    func(parent, project, beside string) folders
		wantRun bool
		// role is the folder the refusal must name.
		role string
		// options are the build's own, for the folder that holds only a mod.
		options []string
	}
	cases := []outcome{
		{"the folder that contains baseq3, in a path with spaces, for both roots",
			func(parent, project, beside string) folders { return folders{parent, project} }, true, "", nil},
		{"the game folder is baseq3 itself",
			func(parent, project, beside string) folders { return folders{filepath.Join(parent, "baseq3"), project} }, false, "game_root", nil},
		{"the project folder is baseq3 itself",
			func(parent, project, beside string) folders { return folders{parent, filepath.Join(project, "baseq3")} }, false, "content_root", nil},
		{"the project folder is a folder beside baseq3",
			func(parent, project, beside string) folders { return folders{parent, beside} }, false, "content_root", nil},
		// A decision, not an accident: the built-in compiler asks every folder
		// for baseq3, as the issue asked. Before NEW_1012 the build accepted a
		// folder holding only the mod directory while readiness (once it asked)
		// would not; now all four say the same thing.
		{"the project folder holds only the mod directory named by fs_game",
			func(parent, project, beside string) folders {
				mod := filepath.Join(filepath.Dir(beside), "mod-only")
				if err := os.MkdirAll(filepath.Join(mod, "themod", "textures"), 0o755); err != nil {
					t.Fatal(err)
				}
				return folders{parent, mod}
			}, false, "content_root",
			[]string{"--option", "compile.mod=themod", "--option", "vis.mod=themod", "--option", "light.mod=themod"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, _, _ := testEnv(t)
			parent, project, _ := layout(t)
			beside := filepath.Join(t.TempDir(), "q3-textures-only")
			if err := os.MkdirAll(filepath.Join(beside, "textures"), 0o755); err != nil {
				t.Fatal(err)
			}
			chosen := c.pick(parent, project, beside)
			bindQ3Map2(t, env, chosen.game, chosen.content)
			before := fingerprint(t, parent, project, beside)

			// 1. Readiness: what Build & Run and Profiles call ready.
			code, out, errOut := runCLI(t, env, "build", "pipelines", "--json")
			if code != 0 {
				t.Fatalf("build pipelines exit %d: %s", code, errOut)
			}
			var rows []struct {
				ID       string `json:"id"`
				Problems []struct {
					Fault   string `json:"fault"`
					Summary string `json:"summary"`
					Fix     string `json:"fix"`
				} `json:"problems"`
			}
			if err := json.Unmarshal([]byte(out), &rows); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			readinessSaid := ""
			for _, row := range rows {
				if row.ID != builtin.Q3FastPreview {
					continue
				}
				for _, problem := range row.Problems {
					if problem.Fault == string(engine.FaultMissingGameData) {
						readinessSaid = problem.Summary + " " + problem.Fix
					}
				}
			}
			if c.wantRun && readinessSaid != "" {
				t.Errorf("readiness refused the folder that contains baseq3: %s", readinessSaid)
			}
			if !c.wantRun && !strings.Contains(readinessSaid, sentence) {
				t.Errorf("readiness must refuse by name, in the build's words (%q); it said %q", sentence, readinessSaid)
			}

			// 2. Preview, and 3. the run.
			source := q3Source(t, "folder.map", "")
			previewArgs := append([]string{"build", "preview", "--pipeline", builtin.Q3FastPreview,
				"--input", "source_map=" + source}, c.options...)
			previewCode, _, previewErr := runCLI(t, env, previewArgs...)
			manifest, runCode, runErr := q3Build(t, env, source, c.options...)
			if c.wantRun {
				if previewCode != 0 || runCode != 0 || manifest == nil {
					failed := ""
					if manifest != nil {
						failed = manifest.Error
					}
					t.Fatalf("a valid folder: preview exit %d (%s), run exit %d (%s %s)", previewCode, previewErr, runCode, runErr, failed)
				}
				// 4. The compiler's own command line: every base path is the
				// build's staged copy, never a folder the user chose.
				staged := filepath.Join(manifest.Directory, "vfs") + string(filepath.Separator)
				if ranSteps(manifest) == 0 {
					t.Fatal("a valid folder compiled nothing")
				}
				for _, step := range manifest.Steps {
					if step.Command == nil {
						t.Fatalf("%s recorded no command", step.ID)
					}
					bases := 0
					for i, arg := range step.Command.Args {
						if arg != "-fs_basepath" {
							continue
						}
						bases++
						if !strings.HasPrefix(step.Command.Args[i+1], staged) {
							t.Errorf("%s: -fs_basepath %s is not the staged copy under %s", step.ID, step.Command.Args[i+1], staged)
						}
					}
					if bases != 2 {
						t.Errorf("%s sent %d base paths, want 2", step.ID, bases)
					}
					if joined := strings.Join(step.Command.Args, "\x00"); strings.Contains(joined, chosen.game) || strings.Contains(joined, chosen.content) {
						t.Errorf("%s was handed a folder the user chose: %v", step.ID, step.Command.Args)
					}
				}
			} else {
				if manifest != nil {
					runErr += " " + manifest.Error
				}
				for name, said := range map[string]string{"preview": previewErr, "run": runErr} {
					if !strings.Contains(said, sentence) || !strings.Contains(said, c.role) {
						t.Errorf("the %s must refuse by name (%s, %q); it said %q", name, c.role, sentence, said)
					}
				}
				if previewCode == 0 || runCode == 0 {
					t.Errorf("a folder with no baseq3: preview exit %d, run exit %d, want both refused", previewCode, runCode)
				}
				// Refused before compile: not one step became a process.
				if manifest != nil && ranSteps(manifest) != 0 {
					t.Errorf("the run refused the folder after starting %d step(s)", ranSteps(manifest))
				}
			}
			if after := fingerprint(t, parent, project, beside); after != before {
				t.Errorf("a folder the user owns changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// A symlink to the right folder is the right folder (q3vfs resolves it before
// anything is linked), and a missing source map is refused as the map, before
// any compile, with the folders untouched. Not Windows: symlinks there need a
// privilege a test cannot assume.
func TestAQuake3FolderReachedThroughALinkAndAMissingMapAreEachRefusedForTheirOwnReason(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks on Windows need a privilege the test cannot assume")
	}
	env, _, _ := testEnv(t)
	project, _ := q3Content(t)
	real := filepath.Join(t.TempDir(), "Quake III Arena")
	if err := os.MkdirAll(filepath.Join(real, "baseq3"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeStandInPK3(t, filepath.Join(real, "baseq3", "pak0.pk3"))
	link := filepath.Join(t.TempDir(), "q3-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	bindQ3Map2(t, env, link, project)
	before := fingerprint(t, real, project)

	manifest, code, stderr := q3Build(t, env, q3Source(t, "linked.map", ""))
	if code != 0 || manifest == nil || ranSteps(manifest) == 0 {
		t.Fatalf("a folder reached through a link: exit %d\n%s", code, stderr)
	}

	missing := filepath.Join(t.TempDir(), "not-there.map")
	manifest, code, stderr = q3Build(t, env, missing)
	said := stderr
	if manifest != nil {
		said += " " + manifest.Error
		for _, step := range manifest.Steps {
			said += " " + step.Error
		}
	}
	if code == 0 || !strings.Contains(said, "source_map") || strings.Contains(said, "CONTAINS baseq3") {
		t.Errorf("a missing map: exit %d, said %q — want a refusal that names the map and not the folders", code, said)
	}
	if manifest != nil && ranSteps(manifest) != 0 {
		t.Errorf("a missing map started %d step(s)", ranSteps(manifest))
	}
	if after := fingerprint(t, real, project); after != before {
		t.Errorf("a folder the user owns changed:\nbefore %s\nafter  %s", before, after)
	}
}

// fingerprint is one digest over every path, mode-independent size and byte of
// the folders given, so "nothing was written there" is a comparison.
func fingerprint(t *testing.T, roots ...string) string {
	t.Helper()
	hash := sha256.New()
	for _, root := range roots {
		var lines []string
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			relative, _ := filepath.Rel(root, path)
			line := root + "|" + filepath.ToSlash(relative)
			if entry.Type()&fs.ModeSymlink != 0 {
				target, _ := os.Readlink(path)
				line += "|link:" + target
			} else if !entry.IsDir() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(data)
				line += "|" + hex.EncodeToString(sum[:])
			}
			lines = append(lines, line)
			return nil
		})
		if err != nil {
			t.Fatalf("fingerprinting %s: %v", root, err)
		}
		sort.Strings(lines)
		hash.Write([]byte(strings.Join(lines, "\n")))
	}
	return hex.EncodeToString(hash.Sum(nil))[:16]
}

// writeStandInPK3 writes a one-member archive that parses as a PK3. It holds no
// id Software content: the member is a note saying what it is.
func writeStandInPK3(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	member, err := archive.Create("README-standin.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write([]byte("stands in for the base game's pak0.pk3; no id Software content here\n")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
