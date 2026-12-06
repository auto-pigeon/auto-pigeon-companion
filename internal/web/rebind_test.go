package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/enginefixture"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/q2fixture"
)

// NEW_992, issue #2: "Companion Q3/Q2 package page keeps showing the game
// folder from before an engine re-bind".
//
// The page draws "Its game folder: …" from the engine list it was handed, so
// what the page shows can only be as fresh as the server's answer. That is
// the half this file holds: the routes the page reads (and the Install it
// presses) take the folder from the binding file on EVERY request — never
// from a copy made when the engine was first listed, and never from the
// process's own memory. The page's half, which is to ask again, is
// testdata/q3package.check.mjs and testdata/rebindjourney.js.
//
// For each family, in one machine:
//
//	bound to A      the list names A, and a preview says where it would write: A
//	bound to B      the list names B, a preview names B, and Install writes into
//	                B — and nothing into A
//	restarted       the same server code over the same files still says B
//	helper missing  the program the engine runs is gone: the engine is "needs
//	                setup" and says so, the folder it was bound to is still B,
//	                and nothing is written
//	helper back     binding the program again makes it ready, at B
func TestAnEngineBoundToAnotherFolderIsNamedByTheNextRead(t *testing.T) {
	type family struct {
		name    string
		api     string
		engine  string
		profile string
		json    []byte
		bind    func(m *machine, root string)
		root    func(t *testing.T, base string) string
		prepare func(m *machine, firstRoot string) (packageID string)
		install map[string]any
		// where is the folder an install of this family writes into, under
		// the game folder.
		where func(root string) string
	}
	families := []family{
		{
			name: "quake2", api: "/api/v1/q2", engine: enginefixture.ProfileQ2ID,
			profile: "aucom.fixture.q2-engine.json", json: enginefixture.ProfileQ2JSON,
			bind: func(m *machine, root string) { m.bindQ2Engine(root) },
			root: func(t *testing.T, base string) string {
				root := filepath.Join(base, "Quake II")
				pak0 := q2fixture.PAK([]string{"pics/colormap.pcx"}, map[string][]byte{"pics/colormap.pcx": q2fixture.PCX()})
				if _, err := q2fixture.Write(filepath.Join(root, "baseq2"), map[string][]byte{"pak0.pak": pak0}); err != nil {
					t.Fatal(err)
				}
				return root
			},
			prepare: func(m *machine, firstRoot string) string {
				buildID := m.q2Build(firstRoot)
				status, body := m.call(http.MethodPost, "/api/v1/q2/packages", map[string]any{
					"build": buildID, "name": "q2rebind",
					"grants": []map[string]any{{"loose": true, "basis": "own_work"}}})
				if status != http.StatusCreated {
					m.t.Fatalf("creating the Quake II package = %d: %v", status, body["error"])
				}
				return body["package"].(map[string]any)["id"].(string)
			},
			where: func(root string) string { return filepath.Join(root, "aup-q2rebind") },
		},
		{
			name: "quake3", api: "/api/v1/q3", engine: enginefixture.ProfileQ3ID,
			profile: "aucom.fixture.q3-engine.json", json: enginefixture.ProfileQ3JSON,
			bind: func(m *machine, root string) { m.bindQ3Engine(root) },
			root: func(t *testing.T, base string) string {
				root := filepath.Join(base, "quake3")
				writeFixtureFile(t, filepath.Join(root, "baseq3", "pak0.pk3"), "PK")
				return root
			},
			prepare: func(m *machine, _ string) string {
				buildID, archive := m.q3Build()
				status, body := m.call(http.MethodPost, "/api/v1/q3/packages", map[string]any{
					"build":   buildID,
					"grants":  []map[string]any{{"archive": archive, "basis": "licensed", "licence": "CC0-1.0"}},
					"include": []string{"LICENSE-apq3011.txt"},
				})
				if status != http.StatusCreated {
					m.t.Fatalf("creating the Quake III package = %d: %v", status, body["error"])
				}
				return body["package"].(map[string]any)["id"].(string)
			},
			// Into the game folder itself, so that the write is observable
			// under the folder the page named.
			install: map[string]any{"into": "game_folder"},
			where:   func(root string) string { return filepath.Join(root, "baseq3") },
		},
	}

	for _, f := range families {
		t.Run(f.name, func(t *testing.T) {
			m := newMachine(t)
			base := t.TempDir()
			rootA := f.root(t, filepath.Join(base, "a"))
			rootB := f.root(t, filepath.Join(base, "b"))
			packageID := f.prepare(m, rootA)
			m.writeProfile(f.profile, f.json)

			install := map[string]any{"package": packageID, "engine": f.engine}
			for key, value := range f.install {
				install[key] = value
			}
			// engineNow is what the page's list says about the engine right now.
			engineNow := func(at *machine) map[string]any {
				t.Helper()
				status, body := at.call(http.MethodGet, f.api+"/engines", nil)
				if status != http.StatusOK {
					t.Fatalf("engines = %d: %v", status, body["error"])
				}
				for _, raw := range body["engines"].([]any) {
					if engine := raw.(map[string]any); engine["id"] == f.engine {
						return engine
					}
				}
				t.Fatalf("the %s fixture engine is not listed: %v", f.name, body["engines"])
				return nil
			}
			// previewRoot is the folder a preview says it would write beside.
			previewRoot := func(at *machine) string {
				t.Helper()
				status, body := at.call(http.MethodPost, f.api+"/installs/preview", install)
				if status != http.StatusOK {
					t.Fatalf("install preview = %d: %v", status, body["error"])
				}
				root, _ := body["installation"].(map[string]any)["game_root"].(string)
				return root
			}
			written := func(root string) int {
				entries, _ := os.ReadDir(f.where(root))
				return len(entries)
			}

			// Bound to A.
			f.bind(m, rootA)
			if got := engineNow(m)["game_root"]; got != rootA {
				t.Fatalf("bound to A, the list names %v, want %s", got, rootA)
			}
			if got := previewRoot(m); got != rootA {
				t.Fatalf("bound to A, a preview names %q, want %s", got, rootA)
			}

			// Bound again, to B, with the server still running: the very
			// next read names B. The first listing above is the "page that
			// was already open" — nothing here tells the server to forget.
			f.bind(m, rootB)
			if got := engineNow(m)["game_root"]; got != rootB {
				t.Fatalf("after a re-bind to B the list still names %v, want %s", got, rootB)
			}
			if got := previewRoot(m); got != rootB {
				t.Fatalf("after a re-bind to B a preview names %q, want %s", got, rootB)
			}
			aBefore, bBefore := written(rootA), written(rootB)
			status, body := m.call(http.MethodPost, f.api+"/installs", install)
			if status != http.StatusCreated {
				t.Fatalf("install = %d: %v", status, body["error"])
			}
			installation := body["installation"].(map[string]any)
			if installation["game_root"] != rootB {
				t.Errorf("the installation names %v, want %s", installation["game_root"], rootB)
			}
			if got := written(rootB); got <= bBefore {
				t.Errorf("Install wrote nothing under %s", f.where(rootB))
			}
			if got := written(rootA); got != aBefore {
				t.Errorf("Install wrote %d file(s) under the OLD folder %s", got-aBefore, f.where(rootA))
			}

			// Restarted: another server over the same files.
			restarted := m.restart()
			if got := engineNow(restarted)["game_root"]; got != rootB {
				t.Errorf("after a restart the list names %v, want %s", got, rootB)
			}

			// The program the engine runs is gone.
			helper := filepath.Join(t.TempDir(), "engine-helper")
			if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			bindHelper(t, m, f.engine, helper, rootB)
			if engine := engineNow(m); engine["set_up"] != true || engine["game_root"] != rootB {
				t.Fatalf("with its program in place the engine is %v", engine)
			}
			if err := os.Remove(helper); err != nil {
				t.Fatal(err)
			}
			missing := engineNow(m)
			problem, _ := missing["problem"].(string)
			if missing["set_up"] != false || missing["game_root"] != rootB || !strings.Contains(problem, "engine-helper") {
				t.Errorf("a missing program: set_up=%v game_root=%v problem=%q — want needs setup, still %s, naming the program",
					missing["set_up"], missing["game_root"], problem, rootB)
			}
			wrote := written(rootB)
			m.call(http.MethodPost, f.api+"/installs/preview", install)
			if written(rootB) != wrote {
				t.Error("a preview with the program missing wrote into the game folder")
			}

			// Bound to a program that exists again: ready, at B.
			f.bind(m, rootB)
			if engine := engineNow(m); engine["set_up"] != true || engine["game_root"] != rootB {
				t.Errorf("after binding the program again the engine is %v", engine)
			}
		})
	}
}

// bindHelper binds an engine to a program at a path of the test's choosing,
// keeping its game folder.
func bindHelper(t *testing.T, m *machine, profileID, program, gameRoot string) {
	t.Helper()
	status, profileBody := m.call(http.MethodGet, "/api/v1/profiles/"+profileID, nil)
	if status != http.StatusOK {
		t.Fatalf("reading %s = %d", profileID, status)
	}
	status, body := m.call(http.MethodPost, "/api/v1/profiles/"+profileID+"/bind", map[string]any{
		"executables": map[string]string{"engine": program},
		"roots":       map[string]string{"game_root": gameRoot, "content_root": m.content},
		"approve":     true,
		"digest":      profileBody["digest"],
	})
	if status != http.StatusOK {
		t.Fatalf("binding %s to %s = %d: %v", profileID, program, status, body["error"])
	}
}

// NEW_992, the sibling of issue #2 on Build & Run: the same fact — where the
// game is, and so where the run will write — drawn from an engine list that
// was loaded when the area was shown. Driven in a real browser, with a Quake II
// build: bound to A, the engine is bound to B under the open page, the person
// comes back to the window, and the page names B, keeps every choice they made,
// and the run writes into B.
func TestBuildAndRunNamesTheNewFolderAfterTheEngineIsBoundAgain(t *testing.T) {
	browser := findBrowser(t)
	if browser == "" {
		t.Skip("no Chrome-family browser on this machine; set AUCOM_TEST_BROWSER to name one")
	}
	m := newMachine(t)
	m.preparePlay(t)
	rootA, _ := m.prepareQ2Play(t)
	rootB := filepath.Join(t.TempDir(), "Quake II moved")
	pak0 := q2fixture.PAK([]string{"pics/colormap.pcx"}, map[string][]byte{"pics/colormap.pcx": q2fixture.PCX()})
	if _, err := q2fixture.Write(filepath.Join(rootB, "baseq2"), map[string][]byte{"pak0.pak": pak0}); err != nil {
		t.Fatal(err)
	}
	// The binding the engine has now, with only the game folder changed.
	rebind := func() {
		_, profileBody := m.call(http.MethodGet, "/api/v1/profiles/"+enginefixture.ProfileQ2ID, nil)
		status, body := m.call(http.MethodPost, "/api/v1/profiles/"+enginefixture.ProfileQ2ID+"/bind", map[string]any{
			"executables": map[string]string{"engine": mustExecutable(t)},
			"roots":       map[string]string{"game_root": rootB, "content_root": m.content},
			"approve":     true, "digest": profileBody["digest"],
		})
		if status != http.StatusOK {
			t.Errorf("binding the engine to the second folder = %d: %v", status, body["error"])
		}
	}
	drivePlayPageWith(t, m, browser, "1280,900", "rebind", "testdata/rebindjourney.js",
		map[string]func(){"/journey/rebind": rebind},
		map[string]any{
			"pipeline_id": "aucom.fixture.q2-pipeline", "engine_id": enginefixture.ProfileQ2ID,
			"root_before": rootA, "root_after": rootB,
		})
}
