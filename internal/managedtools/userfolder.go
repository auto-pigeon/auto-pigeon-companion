package managedtools

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/acquire"
)

// A folder the user chose (the `user_path` route) is not an installation this
// package made, but the archive it was unpacked from shipped its own file
// list: every official EricW and q3map2 archive carries MANIFEST.json, every
// other file with its size and SHA-256 (AUCOM #14, NEW_329D). When the folder
// still carries it, that list is the declaration of what the folder is, and
// the program about to run must belong to a folder that still matches it. A
// folder with no such list is the legacy path — a build somebody made, or
// unpacked without it — and is the person's own to vouch for, as it always was.

// Evidence bases: what a program's digest was held against.
const (
	// EvidenceInstallRecord: the program is in an installation this package
	// made, and every file of it matched the record kept at install time.
	EvidenceInstallRecord = "install_record"
	// EvidenceManifest: the program is in a folder carrying the archive's own
	// MANIFEST.json, and every file the list names matched it.
	EvidenceManifest = "manifest"
	// EvidenceNone: nothing declares what the program should be, so only its
	// actual bytes are recorded.
	EvidenceNone = "none"
)

// ProgramEvidence is what [VerifyProgramEvidence] knows about the file that is
// about to run: the digest of the bytes it hashed, and what that digest was
// held against.
type ProgramEvidence struct {
	// SHA256 is "sha256:<hex>", the format the compatibility records use.
	SHA256 string
	Size   int64
	// Basis is one of the Evidence constants.
	Basis string
	// Files is how many files the declaration covered (0 when there was none).
	Files int
}

// manifestSearchDepth is how many folders above a program its MANIFEST.json
// may be: <root>/bin/qbsp and <root>/q3map2 are the layouts archives use.
const manifestSearchDepth = 3

// VerifyProgramEvidence is [VerifyProgram], and it answers with what it
// hashed: a program that passes is described by the digest of the very bytes
// the check read, not by a second reading of the file.
func VerifyProgramEvidence(toolsRoot, program string) (ProgramEvidence, error) {
	absolute, err := filepath.Abs(program)
	if err != nil {
		return ProgramEvidence{}, err
	}
	managed, err := verifyManaged(toolsRoot, absolute)
	if err != nil {
		return ProgramEvidence{}, err
	}
	basis := EvidenceInstallRecord
	if !managed {
		evidence, found, err := verifyUserFolder(absolute)
		if err != nil || found {
			return evidence, err
		}
		basis = EvidenceNone
	}
	digest, size, err := hashFile(absolute)
	if err != nil {
		return ProgramEvidence{}, err
	}
	return ProgramEvidence{SHA256: "sha256:" + digest, Size: size, Basis: basis}, nil
}

// hashFile is the SHA-256 of a file, and how many bytes were read to get it.
func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), size, nil
}

// verifyUserFolder holds a program to the MANIFEST.json of the folder it is
// in. found is false when no folder at or above the program carries one that
// is an official archive's, which leaves the program to the legacy path.
func verifyUserFolder(program string) (evidence ProgramEvidence, found bool, err error) {
	dir := filepath.Dir(program)
	for up := 0; up <= manifestSearchDepth; up++ {
		manifest, present, readErr := readFolderManifest(dir)
		if readErr != nil {
			return ProgramEvidence{}, true, readErr
		}
		if present {
			evidence, err := holdToManifest(dir, manifest, program)
			return evidence, true, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ProgramEvidence{}, false, nil
}

// readFolderManifest reads dir's MANIFEST.json when it is an official
// archive's. A file of that name that is not JSON, or names a schema no
// official archive uses, is somebody else's document and not a declaration; one
// that names one of ours and cannot be read is a damaged declaration, and that
// is refused rather than treated as no declaration at all.
func readFolderManifest(dir string) (*archiveManifest, bool, error) {
	path := filepath.Join(dir, ArchiveManifestName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxManifestBytes {
		return nil, false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false, nil
	}
	var head struct {
		Schema string `json:"schema"`
	}
	if json.Unmarshal(raw, &head) != nil || !ownSchema(head.Schema) {
		return nil, false, nil
	}
	var manifest archiveManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, true, fmt.Errorf("managedtools: %s is a %s file list that cannot be read (%v); unpack the archive again", path, head.Schema, err)
	}
	return &manifest, true, nil
}

// ownSchema is whether a file-list schema is one an official toolchain
// archive uses.
func ownSchema(schema string) bool {
	for _, tool := range Tools {
		if contains(tool.ArchiveSchemas, schema) {
			return true
		}
	}
	return false
}

// holdToManifest checks every file the list names, in the list's own order,
// and the program against it. The first file that is not what the list says is
// the refusal, by its path.
func holdToManifest(root string, manifest *archiveManifest, program string) (ProgramEvidence, error) {
	list := filepath.Join(root, ArchiveManifestName)
	if len(manifest.Files) == 0 {
		return ProgramEvidence{}, fmt.Errorf("managedtools: %s lists no files, so it cannot say what %s should be; unpack the archive again", list, filepath.Base(program))
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ProgramEvidence{}, fmt.Errorf("managedtools: reading %s: %w", root, err)
	}
	relative, err := filepath.Rel(root, program)
	if err != nil {
		return ProgramEvidence{}, err
	}
	want := filepath.ToSlash(relative)

	var evidence ProgramEvidence
	seen := make(map[string]bool, len(manifest.Files))
	programListed := false
	for _, file := range manifest.Files {
		if err := acquire.CheckRelativePath(file.Path); err != nil {
			return ProgramEvidence{}, fmt.Errorf("managedtools: %s names %q, which %v", list, file.Path, err)
		}
		if !hexDigest.MatchString(file.SHA256) || file.Size < 0 {
			return ProgramEvidence{}, fmt.Errorf("managedtools: %s gives no SHA-256 or size for %s", list, file.Path)
		}
		if seen[file.Path] {
			return ProgramEvidence{}, fmt.Errorf("managedtools: %s names %s twice", list, file.Path)
		}
		seen[file.Path] = true

		target := filepath.Join(root, filepath.FromSlash(file.Path))
		if !within(root, target) {
			return ProgramEvidence{}, fmt.Errorf("managedtools: %s names %q, which is outside the folder", list, file.Path)
		}
		digest, size, err := checkListedFile(realRoot, target, file)
		if err != nil {
			return ProgramEvidence{}, err
		}
		if sameListedPath(file.Path, want) {
			programListed = true
			evidence = ProgramEvidence{SHA256: "sha256:" + digest, Size: size, Basis: EvidenceManifest}
		}
	}
	if !programListed {
		return ProgramEvidence{}, fmt.Errorf("managedtools: %s is not one of the files %s lists, so the folder it is in is not what that list describes; use the program the archive shipped", program, list)
	}
	evidence.Files = len(manifest.Files)
	return evidence, nil
}

// sameListedPath compares a list's path with a program's. Windows and macOS
// folders are case-insensitive, so there a differently-cased spelling is the
// same file.
func sameListedPath(listed, actual string) bool {
	if listed == actual {
		return true
	}
	return runtime.GOOS != "linux" && strings.EqualFold(listed, actual)
}

// checkListedFile is one file of the list against the disk: present, a regular
// file reached without leaving the folder through a link, the size the list
// gave, and the SHA-256 it gave. Permission bits are not compared: a folder
// unpacked by a tool that does not keep them, or copied through a file system
// that has none, holds the same files, and a program that is not executable is
// refused by the resolver with its own sentence.
func checkListedFile(realRoot, target string, file archiveFile) (digest string, size int64, err error) {
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", 0, fmt.Errorf("managedtools: %s is not there, and the MANIFEST.json beside it lists it (%s); unpack the archive again", target, file.Path)
	case err != nil:
		return "", 0, fmt.Errorf("managedtools: checking %s: %w", target, err)
	case !info.Mode().IsRegular():
		return "", 0, fmt.Errorf("managedtools: %s is not a regular file, and the MANIFEST.json beside it lists it as one; unpack the archive again", target)
	}
	if resolved, err := filepath.EvalSymlinks(target); err != nil || !within(realRoot, resolved) {
		return "", 0, fmt.Errorf("managedtools: %s is reached through a link that leaves its folder; unpack the archive again", target)
	}
	if info.Size() != file.Size {
		return "", 0, fmt.Errorf("managedtools: %s is %d bytes and the MANIFEST.json beside it lists %d; it is not the file the archive shipped", target, info.Size(), file.Size)
	}
	digest, size, err = hashFile(target)
	if err != nil {
		return "", 0, fmt.Errorf("managedtools: reading %s: %w", target, err)
	}
	if size != file.Size || digest != file.SHA256 {
		return "", 0, fmt.Errorf("managedtools: %s is not the file the archive shipped (SHA-256 differs from the MANIFEST.json beside it); unpack the archive again", target)
	}
	return digest, size, nil
}
