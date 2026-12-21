package managedtools_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/managedtools"
)

// AUCOM #14 (NEW_1339): a folder the person chose, that still carries the
// MANIFEST.json its archive shipped, is held to it. The folders here are
// disposable copies built under t.TempDir() — nothing of an operator's install
// is read — with the layout and the file-list schema of an EricW release.

const ericwArchiveSchema = "auto-pigeon-ericw-archive-manifest/1"

// userEricW is a disposable EricW folder and its file list.
type userEricW struct {
	root  string
	files map[string][]byte
}

func (u userEricW) path(relative string) string {
	return filepath.Join(u.root, filepath.FromSlash(relative))
}

// newUserEricW writes the programs, a library every one of them loads, and the
// file list that describes them.
func newUserEricW(t *testing.T) userEricW {
	t.Helper()
	u := userEricW{root: filepath.Join(t.TempDir(), "ericw-tools-1.4599"), files: map[string][]byte{
		"bin/qbsp":                   []byte("#!/bin/sh\necho qbsp\n"),
		"bin/vis":                    []byte("#!/bin/sh\necho vis\n"),
		"bin/light":                  []byte("#!/bin/sh\necho light\n"),
		"lib/libembree4.so.4":        []byte("not really embree, but a library a program loads"),
		"share/licenses/embree.txt":  []byte("Apache-2.0 for the fixture"),
		"share/licenses/ericw.txt":   []byte("GPL-3.0-or-later for the fixture"),
		"share/doc/qbsp/README.txt":  []byte("qbsp"),
		"share/doc/light/README.txt": []byte("light"),
	}}
	names := make([]string, 0, len(u.files))
	for name := range u.files {
		names = append(names, name)
	}
	sort.Strings(names)
	var listed []any
	for _, name := range names {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(name, "bin/") {
			mode = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(u.path(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(u.path(name), u.files[name], mode); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(u.files[name])
		listed = append(listed, map[string]any{"path": name, "sha256": hex.EncodeToString(sum[:]),
			"size": len(u.files[name]), "mode": map[bool]string{true: "0755", false: "0644"}[mode == 0o755]})
	}
	u.writeList(t, map[string]any{"schema": ericwArchiveSchema, "root": "ericw-tools-1.4599",
		"platform": "linux-x86_64", "version": "1.4599", "commit": strings.Repeat("c", 40), "files": listed})
	return u
}

func (u userEricW) writeList(t *testing.T, document map[string]any) {
	t.Helper()
	raw, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(u.path("MANIFEST.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (u userEricW) mutateList(t *testing.T, change func(map[string]any)) {
	t.Helper()
	raw, err := os.ReadFile(u.path("MANIFEST.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	change(document)
	u.writeList(t, document)
}

func sha256Of(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderThatStillMatchesItsManifestRunsAndGivesTheProgramsDigest(t *testing.T) {
	u := newUserEricW(t)
	evidence, err := managedtools.VerifyProgramEvidence("", u.path("bin/qbsp"))
	if err != nil {
		t.Fatalf("a pristine folder was refused: %v", err)
	}
	if evidence.Basis != managedtools.EvidenceManifest || evidence.SHA256 != sha256Of(u.files["bin/qbsp"]) ||
		evidence.Size != int64(len(u.files["bin/qbsp"])) || evidence.Files != len(u.files) {
		t.Fatalf("evidence = %+v", evidence)
	}
	// Files the list does not name (a log, a person's notes) are not the list's
	// business, and every program of the folder is verified the same way.
	if err := os.WriteFile(u.path("notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, program := range []string{"bin/vis", "bin/light"} {
		if err := managedtools.VerifyProgram("", u.path(program)); err != nil {
			t.Errorf("%s: %v", program, err)
		}
	}
	// A relative spelling of the same program is the same program.
	t.Chdir(u.root)
	if _, err := managedtools.VerifyProgramEvidence("", "bin/qbsp"); err != nil {
		t.Errorf("a relative program path: %v", err)
	}
}

func TestAFolderWithNoManifestIsTheLegacyPathAndStillRecordsTheDigest(t *testing.T) {
	u := newUserEricW(t)
	if err := os.Remove(u.path("MANIFEST.json")); err != nil {
		t.Fatal(err)
	}
	// Even a program that was changed is accepted here: nothing declares what
	// it should be, so the person is the authority (acquire's `user_path`).
	changed := append(append([]byte{}, u.files["bin/qbsp"]...), []byte("# mine\n")...)
	if err := os.WriteFile(u.path("bin/qbsp"), changed, 0o755); err != nil {
		t.Fatal(err)
	}
	evidence, err := managedtools.VerifyProgramEvidence("", u.path("bin/qbsp"))
	if err != nil {
		t.Fatalf("the legacy path was refused: %v", err)
	}
	if evidence.Basis != managedtools.EvidenceNone || evidence.SHA256 != sha256Of(changed) || evidence.Files != 0 {
		t.Fatalf("evidence = %+v", evidence)
	}
}

func TestAFolderThatIsNotWhatItsManifestListsIsRefusedByTheFileThatDiffers(t *testing.T) {
	cases := []struct {
		name   string
		alter  func(t *testing.T, u userEricW)
		file   string // what the refusal must name
		reason string
	}{
		{name: "a byte appended to qbsp", file: "bin" + string(filepath.Separator) + "qbsp", reason: "bytes", alter: func(t *testing.T, u userEricW) {
			appendTo(t, u.path("bin/qbsp"), "\x00")
		}},
		{name: "qbsp replaced by a program of the same size", file: "bin" + string(filepath.Separator) + "qbsp", reason: "SHA-256 differs", alter: func(t *testing.T, u userEricW) {
			body := []byte(strings.Replace(string(u.files["bin/qbsp"]), "qbsp", "xbsp", 1))
			if err := os.WriteFile(u.path("bin/qbsp"), body, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the library every program loads is gone", file: "libembree4.so.4", reason: "is not there", alter: func(t *testing.T, u userEricW) {
			if err := os.Remove(u.path("lib/libembree4.so.4")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the library was replaced by one of the same size", file: "libembree4.so.4", reason: "SHA-256 differs", alter: func(t *testing.T, u userEricW) {
			body := []byte(strings.ToUpper(string(u.files["lib/libembree4.so.4"])))
			if err := os.WriteFile(u.path("lib/libembree4.so.4"), body, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the library was truncated", file: "libembree4.so.4", reason: "bytes", alter: func(t *testing.T, u userEricW) {
			if err := os.Truncate(u.path("lib/libembree4.so.4"), 3); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a licence file the list names is gone", file: "embree.txt", reason: "is not there", alter: func(t *testing.T, u userEricW) {
			if err := os.Remove(u.path("share/licenses/embree.txt")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a listed file is now a folder", file: "ericw.txt", reason: "not a regular file", alter: func(t *testing.T, u userEricW) {
			if err := os.Remove(u.path("share/licenses/ericw.txt")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(u.path("share/licenses/ericw.txt"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := newUserEricW(t)
			c.alter(t, u)
			// Every program of the folder is refused, not only the one that was
			// changed: a library every one of them loads is no less the program.
			for _, program := range []string{"bin/qbsp", "bin/vis", "bin/light"} {
				evidence, err := managedtools.VerifyProgramEvidence("", u.path(program))
				if err == nil {
					t.Fatalf("%s was accepted: %+v", program, evidence)
				}
				if !strings.Contains(err.Error(), c.file) || !strings.Contains(err.Error(), c.reason) {
					t.Errorf("%s: the refusal does not say %q and %q: %v", program, c.file, c.reason, err)
				}
				if evidence != (managedtools.ProgramEvidence{}) {
					t.Errorf("a refused program carries evidence: %+v", evidence)
				}
			}
		})
	}
}

func TestALinkThatLeavesTheFolderIsNotAFileOfIt(t *testing.T) {
	u := newUserEricW(t)
	outside := filepath.Join(t.TempDir(), "libembree4.so.4")
	if err := os.WriteFile(outside, u.files["lib/libembree4.so.4"], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(u.path("lib/libembree4.so.4")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, u.path("lib/libembree4.so.4")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	// The bytes are right and the file is not: it is somebody else's file the
	// folder reaches, which can change under the folder.
	err := managedtools.VerifyProgram("", u.path("bin/qbsp"))
	if err == nil || !strings.Contains(err.Error(), "libembree4.so.4") || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a linked library: %v", err)
	}

	// A folder inside the folder that is a link out of it is refused the same way.
	u = newUserEricW(t)
	elsewhere := filepath.Join(t.TempDir(), "lib")
	if err := os.Rename(u.path("lib"), elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, u.path("lib")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	err = managedtools.VerifyProgram("", u.path("bin/qbsp"))
	if err == nil || !strings.Contains(err.Error(), "libembree4.so.4") || !strings.Contains(err.Error(), "leaves its folder") {
		t.Fatalf("a linked folder: %v", err)
	}
}

func TestAProgramTheManifestDoesNotListIsNotTheFolderItClaimsToBe(t *testing.T) {
	u := newUserEricW(t)
	// A program put into the folder beside the listed ones, as an attacker or
	// a careless copy would: the list says nothing about it.
	if err := os.WriteFile(u.path("bin/extra"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := managedtools.VerifyProgram("", u.path("bin/extra"))
	if err == nil || !strings.Contains(err.Error(), "extra") || !strings.Contains(err.Error(), "not one of the files") {
		t.Fatalf("an unlisted program: %v", err)
	}
	// The folder's own programs are unaffected by it.
	if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err != nil {
		t.Fatalf("the listed program: %v", err)
	}
}

func TestADamagedOrHostileManifestOfOursIsRefusedAndSomebodyElsesIsNotOurBusiness(t *testing.T) {
	t.Run("a path that escapes the folder", func(t *testing.T) {
		u := newUserEricW(t)
		u.mutateList(t, func(doc map[string]any) {
			doc["files"] = append(doc["files"].([]any), map[string]any{"path": "../outside", "sha256": strings.Repeat("a", 64), "size": 1})
		})
		if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err == nil || !strings.Contains(err.Error(), "../outside") {
			t.Fatalf("an escaping path: %v", err)
		}
	})
	t.Run("a file that is listed with no digest", func(t *testing.T) {
		u := newUserEricW(t)
		u.mutateList(t, func(doc map[string]any) {
			doc["files"].([]any)[0].(map[string]any)["sha256"] = "zz"
		})
		if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err == nil || !strings.Contains(err.Error(), "no SHA-256") {
			t.Fatalf("a digest that is not one: %v", err)
		}
	})
	t.Run("a list with no files", func(t *testing.T) {
		u := newUserEricW(t)
		u.mutateList(t, func(doc map[string]any) { doc["files"] = []any{} })
		if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err == nil || !strings.Contains(err.Error(), "lists no files") {
			t.Fatalf("an empty list: %v", err)
		}
	})
	t.Run("a list of ours that is not readable", func(t *testing.T) {
		u := newUserEricW(t)
		u.mutateList(t, func(doc map[string]any) { doc["files"] = "not a list" })
		if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Fatalf("a damaged list: %v", err)
		}
	})
	t.Run("a MANIFEST.json of another program is no declaration", func(t *testing.T) {
		u := newUserEricW(t)
		u.mutateList(t, func(doc map[string]any) { doc["schema"] = "someone-elses/7" })
		appendTo(t, u.path("bin/qbsp"), "# changed\n")
		if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err != nil {
			t.Fatalf("somebody else's document was held against: %v", err)
		}
	})
	t.Run("a MANIFEST.json that is not JSON is no declaration", func(t *testing.T) {
		u := newUserEricW(t)
		if err := os.WriteFile(u.path("MANIFEST.json"), []byte("Manifest-Version: 1.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err != nil {
			t.Fatalf("a Java-style manifest: %v", err)
		}
	})
}

// A program is checked every time it is about to run, never on the strength of
// an earlier answer: a folder that passes and is then changed — a swap between
// the check and the run, or an eviction of a file it needs — is refused by the
// next ask, and the digest it carried is the digest of the bytes it read then.
func TestAFolderChangedAfterItPassedIsRefusedTheNextTimeItIsAsked(t *testing.T) {
	u := newUserEricW(t)
	before, err := managedtools.VerifyProgramEvidence("", u.path("bin/qbsp"))
	if err != nil {
		t.Fatal(err)
	}
	// Swap the program for a different one, atomically, as an updater would.
	swap := filepath.Join(u.root, "bin", "qbsp.new")
	if err := os.WriteFile(swap, []byte("#!/bin/sh\necho swapped\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(swap, u.path("bin/qbsp")); err != nil {
		t.Fatal(err)
	}
	if _, err := managedtools.VerifyProgramEvidence("", u.path("bin/qbsp")); err == nil || !strings.Contains(err.Error(), "bin"+string(filepath.Separator)+"qbsp") {
		t.Fatalf("a swapped program: %v", err)
	}
	// Put the original back: the same bytes give the same answer and digest.
	if err := os.WriteFile(u.path("bin/qbsp"), u.files["bin/qbsp"], 0o755); err != nil {
		t.Fatal(err)
	}
	after, err := managedtools.VerifyProgramEvidence("", u.path("bin/qbsp"))
	if err != nil || after != before {
		t.Fatalf("restored: %+v, %v (before %+v)", after, err, before)
	}
	// An eviction of a library is refused likewise.
	if err := os.Remove(u.path("lib/libembree4.so.4")); err != nil {
		t.Fatal(err)
	}
	if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err == nil || !strings.Contains(err.Error(), "libembree4.so.4") {
		t.Fatalf("an evicted library: %v", err)
	}
}

// Permission bits are not part of the comparison anywhere, and on a platform
// whose file system folds case a differently-cased spelling is the same file.
func TestNoPermissionBitsAreHeldAgainstAndTheFileSystemsOwnCaseRulesApply(t *testing.T) {
	u := newUserEricW(t)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(u.path("lib/libembree4.so.4"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := managedtools.VerifyProgram("", u.path("bin/qbsp")); err != nil {
		t.Fatalf("a library with other permission bits was refused: %v", err)
	}
	if runtime.GOOS == "linux" {
		return // Linux file names are case-sensitive: BIN/QBSP is some other file.
	}
	if err := managedtools.VerifyProgram("", u.path("BIN/QBSP")); err != nil {
		t.Fatalf("a differently-cased spelling of the same file: %v", err)
	}
}
