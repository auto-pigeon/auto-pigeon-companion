package q2pack

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/q2fixture"
)

// The compiler and the installed game must read the same bytes of a texture
// (auto-pigeon-editor #45, approved as option A by Andrea: the argv stays as
// measured, with no `-filepriority`, and a package whose compiler copy and
// installed copy differ is held until a written reason accepts it).
//
// Every arrangement is NEW_1087's, measured on 2026-12-10 with synthetic
// textures: Yamagi 8.70 `q2ded` (sha256 8423c812… of the staged source build)
// and qbsp 1.4556 (sha256 e48aaa26…) and 1.4599 (sha256 faafbd68…), which
// agreed with each other in every row. This test pins what the package side
// concludes from them; it does not run an engine or a compiler. A row where
// the two copies are the same bytes is a control: a rule that refused every
// override would fail it.

const probe = "textures/aut/probe.wal"

func TestTheCompilerAndTheInstalledGameMustReadTheSameTextureBytes(t *testing.T) {
	// A copy is told apart by its length: a real header, then n bytes.
	copyOf := func(n int) []byte {
		return append(q2fixture.WAL("aut/probe"), bytes.Repeat([]byte{byte(n)}, n)...)
	}
	loose := func(n int) map[string][]byte { return map[string][]byte{probe: copyOf(n)} }
	pak := func(entries ...any) []byte { // name, copy, name, copy…
		var names []string
		members := map[string][]byte{}
		for i := 0; i < len(entries); i += 2 {
			name := entries[i].(string)
			names = append(names, name)
			members[name] = copyOf(entries[i+1].(int))
		}
		return q2fixture.PAK(names, members)
	}
	with := func(files map[string][]byte, path string, data []byte) map[string][]byte {
		files[path] = data
		return files
	}
	pak0 := func(n int) map[string][]byte { return map[string][]byte{"pak0.pak": pak(probe, n)} }

	const (
		agree  = ""
		differ = CodeEngineCompilerDiffer
		unsure = CodeEngineCompilerUnknown
		broken = CodeEngineCompilerUnreadable
	)
	for _, row := range []struct {
		name      string
		base, mod map[string][]byte
		asks      string // the texture name the map gives; aut/probe when empty
		want      string // the code of the problem on the texture, or agree
		foldsName bool   // needs a filesystem that keeps two spellings apart
	}{
		// --- the two sides read different copies -----------------------------
		// engine pak0, qbsp loose.
		{name: "base loose and base pak0, different bytes", base: with(loose(1), "pak0.pak", pak(probe, 2)), want: differ},
		// engine pak1, qbsp loose.
		{name: "base loose, pak0 and pak1", base: with(with(loose(1), "pak0.pak", pak(probe, 2)), "pak1.pak", pak(probe, 3)), want: differ},
		// engine a.pak, qbsp b.pak.
		{name: "a.pak and b.pak", base: map[string][]byte{"a.pak": pak(probe, 7), "b.pak": pak(probe, 8)}, want: differ},
		// qbsp opens nothing for another spelling and compiles with default values.
		{name: "the map asks another case of a loose file", base: loose(1), asks: "aut/Probe", want: differ, foldsName: true},

		// --- the two sides read the same copy: an override is not a fault ----
		{name: "mod loose over base pak0", base: pak0(2), mod: loose(11), want: agree},
		{name: "base loose and mod pak0", base: loose(1), mod: pak0(12), want: agree},
		{name: "mod loose and mod pak0", mod: with(loose(11), "pak0.pak", pak(probe, 12)), want: agree},
		{name: "stock only", base: pak0(2), want: agree},
		{name: "the user's own only", mod: loose(11), want: agree},
		{name: "pak10 over pak2", base: map[string][]byte{"pak2.pak": pak(probe, 4), "pak10.pak": pak(probe, 5)}, want: agree},
		{name: "another PAK over pak0", base: with(pak0(2), "zz.pak", pak(probe, 6)), want: agree},
		// Controls: two copies that are the same bytes read the same either way.
		{name: "base loose and base pak0, the same bytes", base: with(loose(2), "pak0.pak", pak(probe, 2)), want: agree},
		{name: "a.pak and b.pak, the same bytes", base: map[string][]byte{"a.pak": pak(probe, 7), "b.pak": pak(probe, 7)}, want: agree},
		{name: "a mod PAK and a base PAK, the same bytes", base: pak0(2), mod: pak0(2), want: agree},
		{name: "two records of one name, the same bytes", base: map[string][]byte{"pak0.pak": pak(probe, 2, probe, 2)}, want: agree},

		// --- not measured: said, never called equivalent ---------------------
		{name: "a mod PAK and a base PAK, different bytes", base: pak0(2), mod: pak0(12), want: unsure},
		{name: "two spellings of one name in one PAK", base: map[string][]byte{"pak0.pak": pak(probe, 2, "textures/aut/PROBE.WAL", 9)}, want: unsure},

		// --- a copy that cannot be a texture ---------------------------------
		{name: "a truncated mod file over a good base copy", base: pak0(2), mod: map[string][]byte{probe: []byte("short")}, want: broken},
		{name: "a truncated base file", base: map[string][]byte{probe: []byte("short")}, want: broken},
	} {
		t.Run(row.name, func(t *testing.T) {
			asks := row.asks
			if asks == "" {
				asks = "aut/probe"
			}
			w := newWorld(t, asks)
			if err := os.RemoveAll(w.base); err != nil {
				t.Fatal(err)
			}
			if _, err := q2fixture.Write(w.base, map[string][]byte{"pics/colormap.pcx": q2fixture.PCX()}); err != nil {
				t.Fatal(err)
			}
			if _, err := q2fixture.Write(w.base, row.base); err != nil {
				t.Fatal(err)
			}
			if _, err := q2fixture.Write(w.content, row.mod); err != nil {
				t.Fatal(err)
			}
			if row.foldsName && foldsCase(t, w.base) {
				t.Skip("two spellings of a name are one file here")
			}
			plan, err := Prepare(Request{Manifest: w.manifest, Grants: []Grant{{Basis: BasisOwnWork, Loose: true}}})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, problem := range plan.Problems {
				if !strings.HasPrefix(problem.Code, "engine_compiler_") {
					t.Errorf("a problem that is not about the compiler: %s: %s", problem.Code, problem.Message)
					continue
				}
				got = append(got, problem.Code)
				if filepath.IsAbs(problem.Path) || strings.Contains(problem.Message, w.base) || strings.Contains(problem.Message, w.content) {
					t.Errorf("a refusal names a path on this machine: %q", problem.Message)
				}
			}
			switch {
			case row.want == agree && len(got) != 0:
				t.Errorf("the two sides read the same bytes, but the package is held: %v", plan.Problems)
			case row.want != agree && (len(got) != 1 || got[0] != row.want):
				t.Errorf("want one %s, got %v: %v", row.want, got, plan.Problems)
			}
			for _, problem := range plan.Problems {
				if problem.Path != "textures/"+asks+".wal" {
					t.Errorf("the problem names %q, not the texture", problem.Path)
				}
				wantAcceptable := problem.Code != CodeEngineCompilerUnreadable
				if problem.Acceptable != wantAcceptable {
					t.Errorf("%s: acceptable %v, want %v", problem.Code, problem.Acceptable, wantAcceptable)
				}
			}
			// A written reason accepts a difference and an unmeasured arrangement,
			// and never a file that cannot be read.
			if blocked := plan.Blocked(true) != nil; blocked != (row.want == broken) {
				t.Errorf("blocked with a reason: %v, want %v", blocked, row.want == broken)
			}
			if blocked := plan.Blocked(false) != nil; blocked != (row.want != agree) {
				t.Errorf("blocked without a reason: %v", blocked)
			}
		})
	}
}

// A refusal names the texture, the compiler's copy and the installed copy, and
// where each is, and no path on this machine.
func TestTheRefusalNamesTheTextureAndBothSources(t *testing.T) {
	w := newWorld(t, "aut/probe")
	if err := os.RemoveAll(w.base); err != nil {
		t.Fatal(err)
	}
	stock := append(q2fixture.WAL("aut/probe"), 2)
	if _, err := q2fixture.Write(w.base, map[string][]byte{
		probe:      append(q2fixture.WAL("aut/probe"), 1),
		"pak0.pak": q2fixture.PAK([]string{probe}, map[string][]byte{probe: stock}),
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := Prepare(Request{Manifest: w.manifest, Grants: []Grant{{Basis: BasisOwnWork, Loose: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Problems) != 1 {
		t.Fatalf("problems: %v", plan.Problems)
	}
	message := plan.Problems[0].Message
	for _, want := range []string{probe, "loose, " + probe + " in the base game", "in pak0.pak in the base game", "sha256 "} {
		if !strings.Contains(message, want) {
			t.Errorf("the refusal does not say %q: %s", want, message)
		}
	}
}

// qbsp reads a mod folder's archive and this package does not open one: the
// refusal says that exact input rather than that the texture is nowhere.
func TestATextureOnlyInAModArchiveIsReportedAsAnUnsupportedInput(t *testing.T) {
	w := newWorld(t, "aut/probe")
	if _, err := q2fixture.Write(w.content, map[string][]byte{
		"pak0.pak": q2fixture.PAK([]string{probe}, map[string][]byte{probe: q2fixture.WAL("aut/probe")}),
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := Prepare(Request{Manifest: w.manifest, Grants: []Grant{{Basis: BasisOwnWork, Loose: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Problems) != 1 || plan.Problems[0].Code != "missing" || plan.Problems[0].Path != probe ||
		!strings.Contains(plan.Problems[0].Message, "only inside pak0.pak of your content folder") {
		t.Fatalf("a texture only in a content archive: %v", plan.Problems)
	}
}

// An unreadable copy is named, and a reason does not accept it.
func TestAnUnreadableCopyIsNotCalledEquivalent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	if runtime.GOOS == "windows" {
		t.Skip("a Windows mode bit cannot deny a read; the truncated-WAL rows of the matrix cover an unreadable copy there")
	}
	w := newWorld(t, "aut/probe")
	path := filepath.Join(w.content, filepath.FromSlash(probe))
	if _, err := q2fixture.Write(w.content, map[string][]byte{probe: q2fixture.WAL("aut/probe")}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	plan, err := Prepare(Request{Manifest: w.manifest, Grants: []Grant{{Basis: BasisOwnWork, Loose: true}}})
	if err != nil {
		// Packaging reads the file to hash it, and refusing the plan outright
		// is as honest as naming it.
		return
	}
	for _, problem := range plan.Problems {
		if problem.Code == CodeEngineCompilerUnreadable && !problem.Acceptable {
			return
		}
	}
	t.Fatalf("an unreadable texture passed: %v", plan.Problems)
}

// foldsCase says whether the filesystem under dir treats two spellings of a
// name as one file.
func foldsCase(t *testing.T, dir string) bool {
	t.Helper()
	probeFile := filepath.Join(dir, "CaseProbe")
	if err := os.WriteFile(probeFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(probeFile)
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	return err == nil
}
