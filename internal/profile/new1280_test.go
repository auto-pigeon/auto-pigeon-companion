package profile

import (
	"strings"
	"testing"
)

// NEW_1280 (AUCOM #15): an output may be a file under the job's own HOME, and
// its last path element may be a pattern.

// homeOutputTool is a tool whose one action declares the outputs the test
// replaces; everything else about the document is valid.
func homeOutputTool(outputs string) string {
	return `{
  "schema_version": "aucom.profile/1.2", "kind": "tool", "id": "local.home-output", "version": "1.0.0",
  "name": "Home output", "summary": "Writes where a game writes.",
  "publisher": { "name": "Tests" }, "license": { "spdx": "MIT" }, "tool_version": "1",
  "platforms": [ { "platform": { "os": "linux", "arch": "amd64" }, "status": "unverified", "note": "not run here" } ],
  "acquisition": [ { "mode": "user_path", "title": "yours", "hint": "choose the program" } ],
  "executables": [ { "name": "cc", "file": "cc" } ],
  "actions": [ {
    "id": "go", "title": "Go", "executable": "cc",
    "args": [ "--go" ],
    "roots": [ { "role": "workspace", "access": "read_write", "purpose": "work" } ],
    "outputs": [ ` + outputs + ` ]
  } ]
}`
}

func TestAnOutputUnderTheJobsHomeIsAcceptedAndResolvesThere(t *testing.T) {
	document := homeOutputTool(`
      { "name": "log", "role": "game.console.log", "base": "home", "path": ".local/share/game/console.log", "optional": true },
      { "name": "shots", "role": "game.screenshot", "base": "home", "path": ".local/share/game/shot*.png", "glob": true, "optional": true }`)
	decoded, err := Decode([]byte(document))
	if err != nil {
		t.Fatalf("a 1.2 document with a HOME output was refused: %v", err)
	}
	invocation, err := Resolve(decoded, "go", Request{
		Platform:    Platform{OS: "linux", Arch: "amd64"},
		Roots:       map[string]string{RootWorkspace: "/job/workspace"},
		Executables: map[string]string{"cc": "/usr/bin/cc"},
		Home:        "/job/home",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := invocation.Outputs["log"]; got != "/job/home/.local/share/game/console.log" {
		t.Errorf("log resolves to %q, want a path under the job's HOME and not its workspace", got)
	}
	if got := invocation.Outputs["shots"]; got != "/job/home/.local/share/game/shot*.png" {
		t.Errorf("shots resolves to %q", got)
	}

	// With no job to give it a HOME — a preview — the path is a placeholder
	// that is not a directory anywhere, never a guess.
	preview, err := Resolve(decoded, "go", Request{
		Platform:    Platform{OS: "linux", Arch: "amd64"},
		Roots:       map[string]string{RootWorkspace: "/job/workspace"},
		Executables: map[string]string{"cc": "/usr/bin/cc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := preview.Outputs["log"]; !strings.HasPrefix(got, "<the job's HOME>") {
		t.Errorf("a preview resolves the log to %q, want an obvious placeholder", got)
	}
}

func TestADocumentThatMisusesBaseOrGlobIsRefusedByName(t *testing.T) {
	cases := []struct {
		name    string
		outputs string
		want    string
	}{
		{"unknown base", `{ "name": "a", "role": "x.y", "base": "root", "path": "a.log" }`, "working_dir"},
		{"pattern in a directory", `{ "name": "a", "role": "x.y", "base": "home", "path": "d*/a.png", "glob": true }`, "only the last element may be a pattern"},
		{"glob without a pattern", `{ "name": "a", "role": "x.y", "base": "home", "path": "a.png", "glob": true }`, "not a pattern"},
		{"a pattern that does not parse", `{ "name": "a", "role": "x.y", "base": "home", "path": "a[.png", "glob": true }`, "valid pattern"},
		{"a path that leaves HOME", `{ "name": "a", "role": "x.y", "base": "home", "path": "../a.log" }`, ".."},
		{"an absolute path", `{ "name": "a", "role": "x.y", "base": "home", "path": "/etc/passwd" }`, "absolute"},
	}
	for _, c := range cases {
		_, err := Decode([]byte(homeOutputTool(c.outputs)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want a refusal mentioning %q", c.name, err, c.want)
		}
	}
}

// A HOME output is the job's own scratch space: it does not need, and must not
// pretend to need, write access to a root the user chose.
func TestAHomeOutputNeedsNoRootGrant(t *testing.T) {
	document := strings.Replace(homeOutputTool(`{ "name": "log", "role": "x.y", "base": "home", "path": "a.log" }`),
		`"roots": [ { "role": "workspace", "access": "read_write", "purpose": "work" } ],`,
		`"working_dir": { "root": "game_root" }, "roots": [ { "role": "game_root", "access": "read", "purpose": "play" } ],`, 1)
	if _, err := Decode([]byte(document)); err != nil {
		t.Errorf("a HOME output beside a read-only working directory was refused: %v", err)
	}
	// The same output in the working directory is still held to its root.
	inDir := strings.Replace(document, `"base": "home", `, "", 1)
	if _, err := Decode([]byte(inDir)); err == nil || !strings.Contains(err.Error(), "write access") {
		t.Errorf("err = %v, want the old rule kept for outputs in the working directory", err)
	}
}
