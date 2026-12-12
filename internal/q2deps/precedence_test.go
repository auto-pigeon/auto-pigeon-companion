package q2deps

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/q2fixture"
)

// Which copy of one texture name the PACKAGE side takes when two or more
// places hold it (`NEW_1087`, auto-pigeon-editor #45). `content` is the mod
// folder, as `internal/q2pack` passes it, and `base` the game folder.
//
// The comments record what was measured beside it on 2026-12-10 on Linux with
// synthetic textures: the engine (Yamagi 8.70 `q2ded`) and qbsp 1.4556 and
// 1.4599, which agreed with each other in every row, with no `-filepriority`.
// Neither is asked here; this test pins only this package's own choice, so a
// change to it is seen. Whether packaging refuses a map whose compiler copy
// differs is `internal/q2pack`'s (#45, option A), tested there beside this.
func TestWhichCopyOfOneTextureNameAPackageTakes(t *testing.T) {
	const name = "textures/aut/probe.wal"
	const anyCopy = -1
	// Each copy is told apart by its length.
	copyOf := func(n int) []byte { return bytes.Repeat([]byte{byte(n)}, n) }
	loose := func(n int) map[string][]byte { return map[string][]byte{name: copyOf(n)} }
	pak := func(entries ...any) []byte { // name, copy, name, copy…
		var names []string
		members := map[string][]byte{}
		for i := 0; i < len(entries); i += 2 {
			names = append(names, entries[i].(string))
			members[entries[i].(string)] = copyOf(entries[i+1].(int))
		}
		return q2fixture.PAK(names, members)
	}
	pak0 := func(n int) map[string][]byte { return map[string][]byte{"pak0.pak": pak(name, n)} }
	with := func(files map[string][]byte, path string, data []byte) map[string][]byte {
		files[path] = data
		return files
	}

	for _, row := range []struct {
		name         string
		base, mod    map[string][]byte
		asks         string // the path the map asks for; name when empty
		where        Where
		copy         int
		caseSensible bool // needs a filesystem that keeps two spellings apart
	}{
		// engine pak0, qbsp loose: the packaged runtime and the compiler differ.
		{name: "base loose and base pak0", base: with(loose(1), "pak0.pak", pak(name, 2)), where: FromBase, copy: 2},
		// engine pak1, qbsp loose.
		{name: "base loose, pak0, pak1", base: with(with(loose(1), "pak0.pak", pak(name, 2)), "pak1.pak", pak(name, 3)), where: FromBase, copy: 3},
		// engine and qbsp both the mod's loose file.
		{name: "mod loose over base pak0", base: pak0(2), mod: loose(11), where: FromContent, copy: 11},
		// engine on this machine: mod pak0. qbsp: base loose. A package does
		// not carry a content PAK's member, so an installed one finds base too.
		{name: "base loose and mod pak0", base: loose(1), mod: pak0(12), where: FromBase, copy: 1},
		// engine mod pak0, qbsp mod loose.
		{name: "mod loose and mod pak0", mod: with(loose(11), "pak0.pak", pak(name, 12)), where: FromContent, copy: 11},
		{name: "stock only", base: pak0(2), where: FromBase, copy: 2},
		{name: "the user's own only", mod: loose(11), where: FromContent, copy: 11},
		// engine and qbsp use it; the package does not open content PAKs and
		// says the file is missing rather than leave it out quietly.
		{name: "only in a mod PAK", mod: pak0(12), where: Missing},
		{name: "nowhere", where: Missing},
		{name: "pak10 over pak2", base: map[string][]byte{"pak2.pak": pak(name, 4), "pak10.pak": pak(name, 5)}, where: FromBase, copy: 5},
		{name: "another PAK over pak0", base: with(pak0(2), "zz.pak", pak(name, 6)), where: FromBase, copy: 6},
		// engine a.pak; qbsp b.pak.
		{name: "a.pak and b.pak", base: map[string][]byte{"a.pak": pak(name, 7), "b.pak": pak(name, 8)}, where: FromBase, copy: 7},
		// Two records of one name, apart from case or not at all. qbsp takes
		// the last of them in the file (both orders measured). The engine
		// searches a sorted directory, so its pick depends on the whole
		// archive (the first of two in a two-member PAK, the last of two
		// identical ones among 3002): no copy is pinned, only that the base
		// game supplies the name and nothing is packaged.
		{name: "two cases in one PAK", base: map[string][]byte{"pak0.pak": pak(name, 2, "textures/aut/PROBE.WAL", 9)}, where: FromBase, copy: anyCopy},
		{name: "upper case PAK member", base: map[string][]byte{"pak0.pak": pak("TEXTURES/AUT/PROBE.WAL", 13)}, where: FromBase, copy: 13},
		// None of the engine, qbsp and the package finds these.
		{name: "upper case loose file", base: map[string][]byte{"textures/aut/PROBE.WAL": copyOf(14)}, where: Missing, caseSensible: true},
		{name: "backslashes in a member", base: map[string][]byte{"pak0.pak": pak(`textures\aut\probe.wal`, 16)}, where: Missing},
		{name: "empty element in a member", base: map[string][]byte{"pak0.pak": pak("textures//aut/probe.wal", 17)}, where: Missing},
		{name: "dot-dot in a member", base: map[string][]byte{"pak0.pak": pak("textures/x/../aut/probe.wal", 18)}, where: Missing},
		// engine and package find the lower case file; qbsp does not, and
		// compiles with default surface values at exit 0.
		{name: "map asks another case", base: loose(1), asks: "textures/aut/Probe.wal", where: FromBase, copy: 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			root := t.TempDir()
			base := mustWrite(t, filepath.Join(root, "baseq2"), map[string][]byte{"keep": {0}})
			mod := mustWrite(t, filepath.Join(root, "mod"), map[string][]byte{"keep": {0}})
			mustWrite(t, base, row.base)
			mustWrite(t, mod, row.mod)
			if row.caseSensible && caseInsensitive(t, base) {
				t.Skip("two spellings of a name are one file here")
			}
			baseIndex, err := IndexDir(base)
			if err != nil {
				t.Fatal(err)
			}
			modIndex, err := IndexDir(mod)
			if err != nil {
				t.Fatal(err)
			}
			asks := row.asks
			if asks == "" {
				asks = name
			}
			got := Resolve(&Map{References: []Reference{{Kind: KindTexture, Name: "aut/probe", Paths: []string{asks}}}},
				modIndex, baseIndex).Files[0]
			if got.Where != row.where || (row.copy != anyCopy && got.Location.Size != int64(row.copy)) {
				t.Errorf("resolved %s copy %d, want %s copy %d\n%s", got.Where, got.Location.Size, row.where, row.copy,
					listing(t, root))
			}
		})
	}
}
