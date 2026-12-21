package managedtools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A toolchain installation records, per file, the SHA-256 the verified
// archive's own list gave it (AUCOM #58). The archive was checked against the
// release manifest and GitHub when it was installed; this is the same identity
// asked again of the files that are about to be run, because a program that
// prints the right banner need not be the program that was installed.

// InstalledFile is one file of a toolchain installation, relative to its root.
type InstalledFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// VerifyFiles is whether every file of a toolchain installation is still the
// one its archive listed. The Companion's own bundle (Members) is checked by
// the self-update that writes it.
func VerifyFiles(record InstallRecord) error {
	if record.Tool == Companion {
		return nil
	}
	if len(record.Files) == 0 {
		return fmt.Errorf("managedtools: the installation in %s keeps no record of its files (an earlier Companion made it), so they cannot be checked; install it again", record.Dir)
	}
	listed := make(map[string]bool, len(record.Files))
	for _, file := range record.Files {
		path := filepath.Join(record.Dir, filepath.FromSlash(file.Path))
		if !within(record.Dir, path) {
			return fmt.Errorf("managedtools: the record in %s lists %q, which is outside it", record.Dir, file.Path)
		}
		listed[path] = true
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return fmt.Errorf("managedtools: %s is not there; install the toolchain again", path)
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("managedtools: %s is not a regular file; install the toolchain again", path)
		}
		actual, err := fileSHA256(path)
		if err != nil {
			return err
		}
		if actual != file.SHA256 {
			return fmt.Errorf("managedtools: %s is not the file release %s installed (SHA-256 differs); install the toolchain again", path, record.Version)
		}
	}
	for name, program := range record.Programs {
		if !listed[filepath.Clean(program)] {
			return fmt.Errorf("managedtools: the record in %s gives no digest for %s; install the toolchain again", record.Dir, name)
		}
	}
	return nil
}

// verifiedFor is how long the status takes an unchanged-looking installation's
// last answer for the present one.
const verifiedFor = time.Minute

type verification struct {
	seen string
	at   time.Time
	err  error
}

// verifyForStatus is [VerifyFiles] for the status and the coordinator, which
// ask every few seconds: the files are hashed again when one's size, mode or
// modification time differs, and at least once a minute. What is about to be
// run is never asked here — [VerifyProgram] hashes every time.
func (m *Manager) verifyForStatus(record InstallRecord) error {
	var seen strings.Builder
	for _, file := range record.Files {
		info, err := os.Lstat(filepath.Join(record.Dir, filepath.FromSlash(file.Path)))
		if err != nil {
			seen.WriteString("gone;")
			continue
		}
		fmt.Fprintf(&seen, "%d %s %d;", info.Size(), info.Mode(), info.ModTime().UnixNano())
	}
	key := record.Dir + "\x00" + fmt.Sprint(len(record.Files))
	now := m.now()
	m.verifiedMu.Lock()
	defer m.verifiedMu.Unlock()
	if last, ok := m.verified[key]; ok && last.seen == seen.String() && now.Sub(last.at) < verifiedFor {
		return last.err
	}
	err := VerifyFiles(record)
	if m.verified == nil {
		m.verified = map[string]verification{}
	}
	m.verified[key] = verification{seen: seen.String(), at: now, err: err}
	return err
}

// intact is whether an installation can still be read and run.
func intact(ref InstallRef) bool {
	record, err := ReadInstall(ref.Dir)
	return err == nil && VerifyFiles(record) == nil
}

// VerifyProgram is what is asked before any program is run. A program inside a
// toolchain installation — one this tools folder holds, or one found by the
// record above it, as in a folder an earlier copy used — must belong to an
// installation whose files all still match. A program in a folder the person
// chose that still carries its archive's MANIFEST.json must belong to a folder
// that matches it (AUCOM #14, [VerifyProgramEvidence]). Any other program is a
// person's own and is not this package's to judge.
func VerifyProgram(toolsRoot, program string) error {
	_, err := VerifyProgramEvidence(toolsRoot, program)
	return err
}

// verifyManaged is the installation half of [VerifyProgram]: managed is true
// when the program belongs to an installation this package made and that
// installation's files all still match.
func verifyManaged(toolsRoot, program string) (managed bool, err error) {
	// <installation>/bin/qbsp or <installation>/q3map2: the record is at most
	// a few folders up.
	for dir, up := filepath.Dir(program), 0; up < 3; dir, up = filepath.Dir(dir), up+1 {
		if record, err := ReadInstall(dir); err == nil {
			return true, VerifyFiles(record)
		}
	}
	if toolsRoot == "" {
		return false, nil
	}
	for _, id := range []ToolID{EricW, Q3Map2} {
		folder := filepath.Join(toolsRoot, string(id))
		relative, err := filepath.Rel(folder, program)
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		install, _, _ := strings.Cut(relative, string(filepath.Separator))
		if _, err := ReadInstall(filepath.Join(folder, install)); err != nil {
			return true, fmt.Errorf("managedtools: %s is in the tools folder and its installation cannot be checked: %w", program, err)
		}
		return true, fmt.Errorf("managedtools: %s is in an installation but is not one of its files", program)
	}
	return false, nil
}
