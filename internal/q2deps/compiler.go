package q2deps

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// # Which copy of a texture the COMPILER read (auto-pigeon-editor #45)
//
// The engine and qbsp do not search the same way, and a package is installed
// as a mod over the base game, so the file the engine loads is not always the
// file qbsp took its surface flags, value and size from. The measured rule
// (NEW_1087, Yamagi 8.70 and qbsp 1.4556 and 1.4599 agreeing, no
// `-filepriority`):
//
//   - qbsp asks for the exact spelling the map gives it, loose, with no
//     lower-cased second try: a loose file spelled in another case is not read,
//     and qbsp compiles with default surface values at exit 0;
//   - every loose file comes before every archive: the mod folder's, then the
//     base game's;
//   - among one folder's archives `pak<N>` come from the highest N down, and
//     after the other archives, which qbsp takes LAST BY NAME where the engine
//     takes the first;
//   - a name held twice takes the last record, which the engine does not.
//
// Not measured, and so reported rather than guessed (CompilerPick.Unmeasured):
// a name held by both a mod archive and a base archive with different bytes,
// and a name with more than one record in an archive with different bytes.
// qbsp's behaviour with a WAL shorter than its header is measured: it takes
// default surface values at exit 0, so what it read is not what is installed.

// walHeaderSize is the size of a Quake II `miptex_t` header: a 32-byte name,
// the width and height, four mip offsets, a 32-byte animation name, and the
// flags, contents and value.
const walHeaderSize = 100

// maxCompared bounds one texture read to compare it.
const maxCompared = 64 << 20

// CompilerPick is the copy of one reference qbsp read.
type CompilerPick struct {
	// Found is false when qbsp opened nothing and compiled with default
	// surface values.
	Found    bool
	Location Location
	// Unmeasured says why no single copy can be named: an arrangement
	// whose qbsp outcome has not been measured.
	Unmeasured string
}

// CompilerPickOf models qbsp's lookup of path in a mod folder and the base
// game folder it was given as `-gamedir` and `-basedir`. content may be nil
// when the build compiled from the base folder alone.
func CompilerPickOf(path string, content, base *Index) CompilerPick {
	if location, ok := content.FindLooseExact(path); ok {
		return CompilerPick{Found: true, Location: location}
	}
	if location, ok := base.FindLooseExact(path); ok {
		return CompilerPick{Found: true, Location: location}
	}
	inContent, contentHeld := content.compilerArchiveCopy(path)
	inBase, baseHeld := base.compilerArchiveCopy(path)
	switch {
	case contentHeld.Unmeasured != "":
		return contentHeld
	case baseHeld.Unmeasured != "":
		return baseHeld
	case inContent && inBase:
		left, errL := DigestOf(contentHeld.Location)
		right, errR := DigestOf(baseHeld.Location)
		if errL != nil || errR != nil || left != right {
			return CompilerPick{Unmeasured: fmt.Sprintf(
				"both an archive of your content folder (%s) and one of the base game (%s) hold it, and which of them qbsp reads was not measured",
				contentHeld.Location.Archive, baseHeld.Location.Archive)}
		}
		return contentHeld
	case inContent:
		return contentHeld
	case inBase:
		return baseHeld
	}
	return CompilerPick{}
}

// compilerArchiveCopy is the archive copy qbsp takes within this folder.
func (i *Index) compilerArchiveCopy(path string) (bool, CompilerPick) {
	if i == nil {
		return false, CompilerPick{}
	}
	records := i.everyRecord[engineLower(path)]
	if len(records) == 0 {
		return false, CompilerPick{}
	}
	names := map[string]bool{}
	for _, record := range records {
		names[record.Archive] = true
	}
	var archives []string
	for name := range names {
		archives = append(archives, name)
	}
	ordered := compilerArchiveOrder(archives)
	var chosen []Location
	for _, record := range records {
		if record.Archive == ordered[0] {
			chosen = append(chosen, record)
		}
	}
	if len(chosen) > 1 {
		// qbsp takes the last record; the order the records lie in is not kept
		// once an archive is read, so identical copies are the only ones that
		// can be called one.
		first, err := DigestOf(chosen[0])
		for _, other := range chosen[1:] {
			digest, otherErr := DigestOf(other)
			if err != nil || otherErr != nil || digest != first {
				return true, CompilerPick{Unmeasured: fmt.Sprintf(
					"%s holds %d records of it with different bytes, and qbsp takes the last of them",
					ordered[0], len(chosen))}
			}
		}
	}
	return true, CompilerPick{Found: true, Location: chosen[len(chosen)-1]}
}

// compilerArchiveOrder is the order qbsp reads one folder's archives in, the
// first first: `pak<N>` from the highest N down come after the other archives,
// which are taken last by name.
func compilerArchiveOrder(names []string) []string {
	engine := engineArchiveOrder(names)
	var other, numbered []string
	for _, name := range engine {
		var n int
		lower := strings.ToLower(name)
		if _, err := fmt.Sscanf(lower, "pak%d.pak", &n); err == nil && fmt.Sprintf("pak%d.pak", n) == lower {
			numbered = append(numbered, name)
			continue
		}
		other = append(other, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(other)))
	return append(other, numbered...)
}

// DigestOf is the digest of one copy's bytes, spelled `sha256:<hex>`.
func DigestOf(location Location) (string, error) {
	if location.Size > maxCompared {
		return "", fmt.Errorf("q2deps: %s is %d bytes, over the %d this review compares", location.Path, location.Size, maxCompared)
	}
	hash := sha256.New()
	switch location.Origin {
	case Loose:
		file, err := os.Open(location.File)
		if err != nil {
			return "", fmt.Errorf("q2deps: reading %s: %w", location.Path, err)
		}
		defer file.Close()
		if _, err := io.Copy(hash, io.LimitReader(file, maxCompared+1)); err != nil {
			return "", fmt.Errorf("q2deps: reading %s: %w", location.Path, err)
		}
	case Archived:
		file, err := os.Open(location.ArchiveFile)
		if err != nil {
			return "", fmt.Errorf("q2deps: reading %s in %s: %w", location.Path, location.Archive, err)
		}
		defer file.Close()
		if _, err := io.Copy(hash, io.NewSectionReader(file, location.Offset, location.Size)); err != nil {
			return "", fmt.Errorf("q2deps: reading %s in %s: %w", location.Path, location.Archive, err)
		}
	default:
		return "", fmt.Errorf("q2deps: %s is not somewhere a file can be read", location.Path)
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

// ReadableWAL says whether a copy of a texture has at least a header, which is
// what qbsp reads its surface values from.
func ReadableWAL(location Location) bool { return location.Size >= walHeaderSize }
