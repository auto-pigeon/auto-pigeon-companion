//go:build !windows

package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// AUCOM #14 (NEW_1339), from a terminal and through a real job: an EricW folder
// the person chose that still carries the MANIFEST.json its archive shipped is
// held to it. `toolchain check` reports the file that differs, `job run`
// refuses before any process begins, and a job that does run records the
// SHA-256 of the executable it started. The folders are private, disposable
// copies; the programs are fixtures that record their own invocations.

const modernBanner = "2.0.0-alpha11-70-ge923cca3+auto-pigeon.1.4556"

// manifestFolder is an EricW folder: five programs, a library they load, and
// the file list an official archive carries.
type manifestFolder struct {
	root     string
	log      string
	programs map[string]string
	files    map[string][]byte
}

func newManifestFolder(t *testing.T, withManifest bool) manifestFolder {
	t.Helper()
	root := filepath.Join(t.TempDir(), "ericw-tools-1.4599")
	for _, folder := range []string{"bin", "lib", "share/licenses"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(folder)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := manifestFolder{root: root, log: filepath.Join(t.TempDir(), "invocations.log"), files: map[string][]byte{}}
	banners := map[string]string{}
	for _, name := range []string{"qbsp", "vis", "light", "bspinfo", "bsputil"} {
		banners[name] = modernBanner
	}
	m.programs = compatPrograms(t, filepath.Join(root, "bin"), m.log, banners)
	for name, path := range m.programs {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m.files["bin/"+name] = body
	}
	m.files["lib/libembree4.so.4"] = []byte("a library the programs load")
	m.files["share/licenses/ericw.txt"] = []byte("GPL-3.0-or-later")
	for _, name := range []string{"lib/libembree4.so.4", "share/licenses/ericw.txt"} {
		if err := os.WriteFile(m.path(name), m.files[name], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if withManifest {
		names := make([]string, 0, len(m.files))
		for name := range m.files {
			names = append(names, name)
		}
		sort.Strings(names)
		var listed []any
		for _, name := range names {
			sum := sha256.Sum256(m.files[name])
			listed = append(listed, map[string]any{"path": name, "sha256": hex.EncodeToString(sum[:]), "size": len(m.files[name]), "mode": "0644"})
		}
		raw, _ := json.Marshal(map[string]any{"schema": "auto-pigeon-ericw-archive-manifest/1", "root": "ericw-tools-1.4599",
			"platform": "linux-x86_64", "version": "1.4599", "commit": strings.Repeat("c", 40), "files": listed})
		if err := os.WriteFile(m.path("MANIFEST.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (m manifestFolder) path(relative string) string {
	return filepath.Join(m.root, filepath.FromSlash(relative))
}

func (m manifestFolder) digest(program string) string {
	sum := sha256.Sum256(m.files["bin/"+program])
	return "sha256:" + hex.EncodeToString(sum[:])
}

// runCompile starts the compile action and returns the exit code, the job's
// record as the command line prints it (nil when no job was admitted), and
// everything the command said.
func runCompile(t *testing.T, env *Env, source string) (int, map[string]any, string) {
	t.Helper()
	code, out, errOut := runCLI(t, env, "job", "run", "--profile", ericwQ1, "--action", "compile", "--input", "source_map="+source, "--json")
	// The program's own output precedes the record, which is printed whole.
	var record map[string]any
	start := strings.Index(out, "{\n  \"schema_version\"")
	if start < 0 || json.Unmarshal([]byte(out[start:]), &record) != nil {
		return code, nil, out + errOut
	}
	return code, record, out + errOut
}

func commandProgram(record map[string]any) map[string]any {
	command, _ := record["command"].(map[string]any)
	program, _ := command["program"].(map[string]any)
	return program
}

func TestAManifestFolderIsCheckedAtCheckAndAtRunAndTheJobRecordsTheDigest(t *testing.T) {
	env := acquireEnv(t)
	m := newManifestFolder(t, true)
	source := filepath.Join(t.TempDir(), "room.map")
	if err := os.WriteFile(source, []byte("{ \"classname\" \"worldspawn\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bindCompat(t, env, m.programs)

	// 1. The pristine folder: compatible, and the job that runs records which
	// compiler it was, by the digest of the bytes that were verified.
	code, out, errOut := runCLI(t, env, "toolchain", "check", ericwQ1)
	if code != 0 || strings.Contains(out, "incompatible") {
		t.Fatalf("a pristine folder: toolchain check exited %d: %s%s", code, out, errOut)
	}
	code, record, said := runCompile(t, env, source)
	if record == nil {
		t.Fatalf("a pristine folder: no job record (exit %d): %s", code, said)
	}
	program := commandProgram(record)
	if program["basis"] != "manifest" || program["sha256"] != m.digest("qbsp") || int(program["files"].(float64)) != len(m.files) {
		t.Fatalf("the job record's program = %v; want the manifest basis and qbsp's digest %s\n%s", program, m.digest("qbsp"), said)
	}
	if record["schema_version"] != "aucom.job/1.7" {
		t.Errorf("schema_version = %v", record["schema_version"])
	}
	started := len(compiled(t, m.log))
	if started == 0 {
		t.Fatalf("the pristine folder's qbsp was never started: %s", said)
	}

	// 2. The same folder, one byte appended to qbsp (what NEW_329D found
	// reported as compatible, with a compile that succeeded).
	appendByte(t, m.path("bin/qbsp"))
	code, out, errOut = runCLI(t, env, "toolchain", "check", ericwQ1)
	if code == 0 || !strings.Contains(out+errOut, filepath.Join("bin", "qbsp")) {
		t.Fatalf("a changed qbsp: toolchain check exited %d and did not name it: %s%s", code, out, errOut)
	}
	code, record, said = runCompile(t, env, source)
	if code == 0 || !strings.Contains(said, filepath.Join("bin", "qbsp")) || !strings.Contains(said, "bytes") {
		t.Fatalf("a changed qbsp: job run exited %d without naming the file: %s", code, said)
	}
	if record != nil && commandProgram(record) != nil {
		t.Errorf("a refused job carries program evidence: %v", commandProgram(record))
	}
	if len(compiled(t, m.log)) != started {
		t.Fatalf("a program was started from a folder that is not its manifest's: %v", compiled(t, m.log))
	}
	restore(t, m, "bin/qbsp", 0o755)

	// 3. The library every program loads is missing.
	if err := os.Remove(m.path("lib/libembree4.so.4")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, env, "toolchain", "check", ericwQ1)
	if code == 0 || !strings.Contains(out+errOut, "libembree4.so.4") || !strings.Contains(out+errOut, "is not there") {
		t.Fatalf("a missing library: toolchain check exited %d: %s%s", code, out, errOut)
	}
	code, _, said = runCompile(t, env, source)
	if code == 0 || !strings.Contains(said, "libembree4.so.4") {
		t.Fatalf("a missing library: job run exited %d without naming it: %s", code, said)
	}
	if len(compiled(t, m.log)) != started {
		t.Fatalf("a program was started with its library missing: %v", compiled(t, m.log))
	}
	restore(t, m, "lib/libembree4.so.4", 0o644)

	// 4. Put right, it checks clean again; a swap AFTER a passing check is
	// refused by the run that follows, because nothing believes an earlier answer.
	if code, out, errOut = runCLI(t, env, "toolchain", "check", ericwQ1); code != 0 {
		t.Fatalf("a restored folder: toolchain check exited %d: %s%s", code, out, errOut)
	}
	if err := os.WriteFile(m.path("bin/qbsp.new"), []byte("#!/bin/sh\necho swapped\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(m.path("bin/qbsp.new"), m.path("bin/qbsp")); err != nil {
		t.Fatal(err)
	}
	code, _, said = runCompile(t, env, source)
	if code == 0 || !strings.Contains(said, filepath.Join("bin", "qbsp")) {
		t.Fatalf("a swapped qbsp: job run exited %d: %s", code, said)
	}
	if len(compiled(t, m.log)) != started {
		t.Fatalf("a swapped program was started: %v", compiled(t, m.log))
	}
}

func appendByte(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
}

func restore(t *testing.T, m manifestFolder, relative string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(m.path(relative), m.files[relative], mode); err != nil {
		t.Fatal(err)
	}
}

// The folders that carry no file list are the legacy path, and are accepted as
// they always were; the job still names the bytes it started.
func TestAFolderWithNoManifestStillRunsAndTheJobRecordsWhatItStarted(t *testing.T) {
	env := acquireEnv(t)
	m := newManifestFolder(t, false)
	source := filepath.Join(t.TempDir(), "room.map")
	if err := os.WriteFile(source, []byte("{ \"classname\" \"worldspawn\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bindCompat(t, env, m.programs)

	if code, out, errOut := runCLI(t, env, "toolchain", "check", ericwQ1); code != 0 {
		t.Fatalf("toolchain check exited %d: %s%s", code, out, errOut)
	}
	// A missing library is the person's own affair here: nothing says it is needed.
	if err := os.Remove(m.path("lib/libembree4.so.4")); err != nil {
		t.Fatal(err)
	}
	code, record, said := runCompile(t, env, source)
	if record == nil {
		t.Fatalf("no job record (exit %d): %s", code, said)
	}
	program := commandProgram(record)
	if program["basis"] != "none" || program["sha256"] != m.digest("qbsp") || program["files"] != nil {
		t.Fatalf("the legacy job's program = %v; want basis none and qbsp's digest %s", program, m.digest("qbsp"))
	}
	if len(compiled(t, m.log)) == 0 {
		t.Fatalf("the legacy folder's qbsp was not started: %s", said)
	}
}
