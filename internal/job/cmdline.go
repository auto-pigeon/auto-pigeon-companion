package job

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// An engine that keeps a fixed number of characters of its command line.
//
// vkQuake keeps the first 255 characters of its WHOLE command line, the path of
// its own program included, and executes whatever `+` commands are left. 244F
// measured it: with a stage path of 64 hex characters, `+map aut244f` arrived
// as `+ma`, the engine said `Unknown command "ma"` and played its demo loop.
// NEW_310 saw the same as `+map new3`. Neither said a word: the engine is
// started, a map loads or does not, and the cut is the only thing that went
// wrong (AUCOM #7).
//
// # Where the length goes
//
// Under `APPIMAGE_EXTRACT_AND_RUN=1` the program the engine sees as argv[0] is
//
//	<TMPDIR>/appimage_extracted_<32 hex>/AppRun
//
// — measured on vkQuake 1.36.0 (its own `Command line:` line prints it). TMPDIR
// is the job's, which is `<job store>/<job id>/tmp`: the user's data directory,
// then a 29-character job id. That is about 140 characters before the first
// argument on a typical machine, and more than the whole budget on a deep one.
//
// So two things are done, in this order, and the second only when the first
// is not enough:
//
//  1. the arguments stay short (a profile names its base directory `.` and runs
//     in it, which is what join already did);
//  2. a job whose line still would not fit is started with a TMPDIR that is a
//     short link to its own tmp directory (see [shortTemp]).
//
// And when even that cannot make the line fit — a program installed under a
// path of its own that is too long, or a map name that alone is — the job is
// refused, before the engine starts, naming what is long and by how much.

// commandLineLimits is the number of characters of its command line an engine
// keeps, by the `runtime` its profile declares. Only an engine somebody has
// measured is listed: a limit nobody measured is a guess, and a refusal made on
// a guess stops a game that would have started.
var commandLineLimits = map[string]int{
	"vkquake": 255,
}

// commandLineLimit is the limit for an engine profile, and zero for anything
// else, which is not checked.
func commandLineLimit(p profile.Profile) int {
	engine, ok := p.(*profile.EngineProfile)
	if !ok {
		return 0
	}
	return commandLineLimits[engine.Runtime]
}

// What the AppImage runtime names the directory it extracts into, under TMPDIR:
// this prefix and 32 hex characters, and the program inside it.
const (
	appImageExtractPrefix = "appimage_extracted_"
	appImageHexLength     = 32
	appImageEntry         = "AppRun"
)

// isAppImage reports whether an executable is run through the AppImage runtime
// in a way that puts its extraction directory on the command line: the action
// asked for extract-and-run, and the file is an AppImage by its name.
func isAppImage(executable string, env map[string]string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	return env["APPIMAGE_EXTRACT_AND_RUN"] != "" && strings.HasSuffix(strings.ToLower(executable), ".appimage")
}

// argv0Under is the program path the engine will see when its TMPDIR is temp.
func argv0Under(executable string, appImage bool, temp string) string {
	if !appImage {
		return executable
	}
	return filepath.Join(temp, appImageExtractPrefix+strings.Repeat("0", appImageHexLength), appImageEntry)
}

// commandLineLength is the characters an engine counts: its argv joined by
// single spaces.
func commandLineLength(argv0 string, args []string) int {
	n := len(argv0)
	for _, arg := range args {
		n += 1 + len(arg)
	}
	return n
}

// commandLineFit is the outcome of checking one job's command line.
type commandLineFit struct {
	// Temp is the directory TMPDIR, TEMP and TMP name for this job.
	Temp string
	// Release removes a short link made for the job. Never nil.
	Release func()
}

// fitCommandLine decides the TMPDIR a limited engine is started with, or
// refuses the job.
//
// l.Temp is used when the line fits with it. A job that does not fit with it
// gets a short link; one that does not fit even then is refused with a sentence
// that names the part to shorten.
func fitCommandLine(limit int, executable string, args []string, env map[string]string, l layout) (commandLineFit, error) {
	fit := commandLineFit{Temp: l.Temp, Release: func() {}}
	if limit <= 0 {
		return fit, nil
	}
	appImage := isAppImage(executable, env)
	if commandLineLength(argv0Under(executable, appImage, l.Temp), args) <= limit {
		return fit, nil
	}
	if appImage {
		link, release, err := shortTemp(l.Temp)
		if err == nil {
			if commandLineLength(argv0Under(executable, appImage, link), args) <= limit {
				return commandLineFit{Temp: link, Release: release}, nil
			}
			release()
		}
	}

	return fit, failure.As(failure.CommandLineTooLong, commandLineRefusal(limit, executable, appImage, args))
}

// commandLineRefusal names what is too long, how long it is and what to do.
func commandLineRefusal(limit int, executable string, appImage bool, args []string) error {
	argv0 := executable
	where := "the program's own path"
	if appImage {
		// What the engine sees is the AppImage's extraction directory, which
		// lives under a short link in the job's temp folder; its length is the
		// shortest this build can make it, not the length of the file's own
		// path.
		argv0 = argv0Under(executable, true, shortTempExample)
		where = "the folder the AppImage unpacks into"
	}
	line := commandLineLength(argv0, args)
	var long []string
	for _, arg := range args {
		if len(arg) > 40 {
			long = append(long, fmt.Sprintf("%q (%d characters)", arg, len(arg)))
		}
	}
	detail := ""
	if len(long) > 0 {
		detail = " The long argument(s): " + strings.Join(long, ", ") + "."
	}
	remedy := "Use a shorter map name or game folder name"
	if !appImage {
		remedy = "Move the program to a folder with a shorter path, or use a shorter map name or game folder name"
	}

	return fmt.Errorf("job: %s keeps only the first %d characters of its command line and this one is %d — %s alone is %d of them — so a map or folder name would be cut short and the wrong thing would load.%s %s, then play again",
		filepath.Base(executable), limit, line, where, len(argv0), detail, remedy)
}

// shortTempExample is a representative short temp path, for the length a
// refusal reports. The real one is made by [shortTemp] and is no longer than
// this on any machine whose runtime directory is a normal one.
const shortTempExample = "/run/user/1000/aucom-00000000"

// shortTemp makes a short path that is a link to temp, and a function that
// removes the link.
//
// The link goes where a short path is safe to make: the user's own runtime
// directory when there is one — it is private to the user and short — and the
// system temp directory when there is not. The name carries random characters
// and the link is created with [os.Symlink], which fails when the name exists,
// so nothing already there is followed or replaced. Removing it removes the
// link only; the directory it points at is the job's own and is cleaned up with
// the job like any other.
func shortTemp(temp string) (string, func(), error) {
	if runtime.GOOS == "windows" {
		return "", nil, fmt.Errorf("job: no short temp directory on Windows")
	}
	lastErr := fmt.Errorf("job: no directory to make a short temp link in")
	for _, base := range shortTempBases() {
		for attempt := 0; attempt < 5; attempt++ {
			var random [4]byte
			if _, err := rand.Read(random[:]); err != nil {
				return "", nil, err
			}
			link := filepath.Join(base, "aucom-"+hex.EncodeToString(random[:]))
			err := os.Symlink(temp, link)
			if err == nil {
				return link, func() {
					// Only ever the link: Remove does not follow it.
					if info, err := os.Lstat(link); err == nil && info.Mode()&os.ModeSymlink != 0 {
						os.Remove(link)
					}
				}, nil
			}
			lastErr = err
			if !os.IsExist(err) {
				break
			}
		}
	}

	return "", nil, lastErr
}

// shortTempBases are the directories a short link may be made in, shortest
// first. The runtime directory counts only when it is a directory the user owns
// alone.
func shortTempBases() []string {
	var bases []string
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && info.Mode().Perm()&0o077 == 0 {
			bases = append(bases, dir)
		}
	}

	return append(bases, os.TempDir())
}
