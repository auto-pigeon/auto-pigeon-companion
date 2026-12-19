package job

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
)

// NEW_1280: an engine's console log and screenshots are kept with its job
// (AUCOM #15), and an engine that keeps only the start of its command line is
// started with a line that fits or not at all (AUCOM #7).

// engineOutputs is the three outputs the built-in vkQuake profile declares,
// verbatim in shape.
func engineOutputs() []map[string]any {
	return []map[string]any{
		{"name": "engine_console", "title": "Engine console log", "role": "engine.console.log", "base": "home", "path": ".local/share/vkQuake/qconsole.log", "optional": true},
		{"name": "engine_screenshots", "title": "Screenshots", "role": "engine.screenshot", "base": "home", "path": ".local/share/vkQuake/vkquake*.*", "glob": true, "optional": true},
		{"name": "engine_game_screenshots", "title": "Screenshots in the game folder", "role": "engine.screenshot", "base": "home", "path": ".local/share/vkQuake/auto-pigeon/vkquake*.*", "glob": true, "optional": true},
	}
}

// sessionAction is an engine action that runs the helper's `engine-session`.
func sessionAction(id string, mode string, extra ...any) fixtureAction {
	args := append([]any{helperFlag, mode}, extra...)
	return fixtureAction{
		ID:          id,
		Title:       "A session " + id,
		Executable:  "helper",
		SessionRole: "client",
		Args:        args,
		Outputs:     engineOutputs(),
		Environment: map[string]any{"set": map[string]any{"APPIMAGE_EXTRACT_AND_RUN": "1"}},
		Roots: []map[string]any{
			{"role": "workspace", "access": "read_write", "purpose": "scratch space"},
		},
	}
}

// artifactsByName groups published artifacts the way a page lists them.
func artifactsByName(j *Job) map[string][]Artifact {
	out := map[string][]Artifact{}
	for _, artifact := range j.Artifacts {
		out[artifact.Name] = append(out[artifact.Name], artifact)
	}
	return out
}

func baseNames(artifacts []Artifact) []string {
	var names []string
	for _, artifact := range artifacts {
		names = append(names, filepath.Base(artifact.Path))
	}
	sort.Strings(names)
	return names
}

func waitGone(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s was still there 10s after the job ended", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAnEngineSessionKeepsItsConsoleLogAndScreenshotsAfterItsHomeIsCleanedUp(t *testing.T) {
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.session", sessionAction("play_map", "engine-session")))
	finished := h.runToEnd(h.helperRequest("test.new1280.session", "play_map"))
	if finished.State != Succeeded {
		t.Fatalf("state = %s, want succeeded (error: %s)", finished.State, finished.Error)
	}
	home := h.store.layout(finished.ID).Home
	waitGone(t, home)

	by := artifactsByName(finished)
	console := by["engine_console"]
	if len(console) != 1 || console[0].Missing {
		t.Fatalf("the console log was not kept: %+v", finished.Artifacts)
	}
	text, err := os.ReadFile(console[0].Path)
	if err != nil {
		t.Fatalf("reading the kept console log after HOME was removed: %v", err)
	}
	if !strings.Contains(string(text), "Host_Error: the map is missing") {
		t.Errorf("the kept log is %q", text)
	}
	if got := baseNames(console); len(got) != 1 || got[0] != "qconsole.log" {
		t.Errorf("console artifacts = %v, want qconsole.log", got)
	}
	if got := baseNames(by["engine_screenshots"]); strings.Join(got, ",") != "vkquake0000.png,vkquake0001.png" {
		t.Errorf("screenshots = %v, want the two numbered files beside the log and not the planted link", got)
	}
	if got := baseNames(by["engine_game_screenshots"]); strings.Join(got, ",") != "vkquake0002.png" {
		t.Errorf("game folder screenshots = %v", got)
	}

	// Nothing nobody declared: not the engine's own config, not a graphics
	// cache, not what a planted link points at.
	for _, artifact := range finished.Artifacts {
		if artifact.Missing {
			continue
		}
		switch filepath.Base(artifact.Path) {
		case "vkQuake.cfg", "index", "hostname", "vkquake0009.png":
			t.Errorf("published %s, which no output declared", artifact.Path)
		}
		data, err := os.ReadFile(artifact.Path)
		if err != nil {
			t.Fatalf("reading %s: %v", artifact.Path, err)
		}
		if artifact.SHA256 == "" || artifact.Size != int64(len(data)) {
			t.Errorf("%s: digest %q, size %d, want both recorded", artifact.Path, artifact.SHA256, artifact.Size)
		}
	}
}

func TestKeptEngineFilesAreTheUsersOwnAndPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX ownership and modes")
	}
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.owner", sessionAction("play_map", "engine-session")))
	finished := h.runToEnd(h.helperRequest("test.new1280.owner", "play_map"))
	if finished.State != Succeeded {
		t.Fatalf("state = %s (%s)", finished.State, finished.Error)
	}
	if len(finished.Artifacts) == 0 {
		t.Fatal("nothing was kept")
	}
	for _, artifact := range finished.Artifacts {
		if artifact.Missing {
			continue
		}
		info, err := os.Lstat(artifact.Path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, want 0600", artifact.Path, info.Mode().Perm())
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
			t.Errorf("%s is owned by uid %d, not the user running the Companion (%d)", artifact.Path, stat.Uid, os.Getuid())
		}
		dir, err := os.Stat(filepath.Dir(artifact.Path))
		if err != nil {
			t.Fatal(err)
		}
		if dir.Mode().Perm() != 0o700 {
			t.Errorf("%s is %v, want 0700", filepath.Dir(artifact.Path), dir.Mode().Perm())
		}
	}
}

func TestOneJobsEngineFilesAreNeverAnotherJobsArtifacts(t *testing.T) {
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.apart",
		sessionAction("play_map", "engine-session"),
		sessionAction("play_package", "echo", "no files at all")))
	first := h.runToEnd(h.helperRequest("test.new1280.apart", "play_map"))
	second := h.runToEnd(h.helperRequest("test.new1280.apart", "play_package"))
	if first.State != Succeeded || second.State != Succeeded {
		t.Fatalf("states %s, %s (%s %s)", first.State, second.State, first.Error, second.Error)
	}
	for _, artifact := range second.Artifacts {
		if !artifact.Missing && artifact.Path != "" {
			t.Errorf("a job that wrote nothing was given %s", artifact.Path)
		}
	}
	for _, artifact := range first.Artifacts {
		if artifact.Missing {
			continue
		}
		if !strings.HasPrefix(artifact.Path, h.store.layout(first.ID).Artifacts) {
			t.Errorf("%s is outside the job's own artifact directory", artifact.Path)
		}
	}
	// The optional log of the job that wrote none is a recorded fact.
	var missing bool
	for _, artifact := range second.Artifacts {
		if artifact.Name == "engine_console" && artifact.Missing && artifact.Optional {
			missing = true
		}
	}
	if !missing {
		t.Errorf("an engine that wrote no log should record it absent: %+v", second.Artifacts)
	}
}

func TestAStoppedEngineStillLeavesItsLogBehind(t *testing.T) {
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.stop", sessionAction("play_map", "engine-session", "60")))
	submitted, err := h.service.Submit(h.helperRequest("test.new1280.stop", "play_map"))
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(h.store.layout(submitted.ID).Home, ".local", "share", "vkQuake", "qconsole.log")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(log); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the engine never wrote its log")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := h.service.Cancel(submitted.ID); err != nil {
		t.Fatal(err)
	}
	stopped := h.waitFor(submitted.ID)
	if stopped.State != Cancelled {
		t.Fatalf("state = %s, want cancelled", stopped.State)
	}
	console := artifactsByName(stopped)["engine_console"]
	if len(console) != 1 || console[0].Missing {
		t.Fatalf("a stopped session lost its log: %+v", stopped.Artifacts)
	}
	if text, err := os.ReadFile(console[0].Path); err != nil || !strings.Contains(string(text), "Console initialized.") {
		t.Errorf("kept log %q, %v", text, err)
	}
}

func TestAHugeConsoleLogKeepsItsEndAndSaysItWasCut(t *testing.T) {
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.big", sessionAction("play_map", "engine-session-big")))
	finished := h.runToEnd(h.helperRequest("test.new1280.big", "play_map"))
	if finished.State != Succeeded {
		t.Fatalf("state = %s (%s)", finished.State, finished.Error)
	}
	console := artifactsByName(finished)["engine_console"]
	if len(console) != 1 || console[0].Missing {
		t.Fatalf("no log kept: %+v", finished.Artifacts)
	}
	if !console[0].Truncated || console[0].Size != maxHomeOutputBytes {
		t.Errorf("truncated=%v size=%d, want the last %d bytes and a flag saying so", console[0].Truncated, console[0].Size, maxHomeOutputBytes)
	}
	data, err := os.ReadFile(console[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "THE LAST LINE\n") {
		t.Errorf("the end of the log was not kept")
	}
}

// --- the command line (AUCOM #7) --------------------------------------------

// limitedEngine makes the fixture engine one whose command line is limited,
// and returns a path to the helper with an AppImage name.
func limitedEngine(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("AppImage is a Linux packaging")
	}
	commandLineLimits["test-engine"] = 255
	t.Cleanup(func() { delete(commandLineLimits, "test-engine") })
	link := filepath.Join(t.TempDir(), "vkQuake-1.36.0-x86_64.AppImage")
	if err := os.Symlink(helperPath(t), link); err != nil {
		t.Fatal(err)
	}
	return link
}

// shortDir is a private directory with a short path. t.TempDir is named after
// the test, which is longer than the paths these tests are about.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "j")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// shortStore opens a job store under a short path.
func shortStore(t *testing.T) func(*Options) { return deepStore(t, 0) }

// deepStore opens a job store under a path of the given extra length.
func deepStore(t *testing.T, extra int) func(*Options) {
	return func(o *Options) {
		root := filepath.Join(shortDir(t), strings.Repeat("d", extra), "jobs")
		store, err := OpenStore(root)
		if err != nil {
			t.Fatal(err)
		}
		o.Store = store
	}
}

func playAction(mapName string) fixtureAction {
	action := sessionAction("play_map", "engine-session")
	action.Args = []any{helperFlag, "engine-session", "+map", mapName, "-basedir", ".", "-game", "auto-pigeon", "-condebug"}
	return action
}

func tempReported(t *testing.T, h *harness, id string) string {
	t.Helper()
	out := h.mustLog(id, "stdout")
	for _, line := range strings.Split(out, "\n") {
		if value, ok := strings.CutPrefix(line, "TMPDIR="); ok {
			return value
		}
	}
	t.Fatalf("the session did not say its TMPDIR: %q", out)
	return ""
}

func TestAnEnginePathThatFitsKeepsTheJobsOwnTemp(t *testing.T) {
	exe := limitedEngine(t)
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.fits", playAction("new310-sealed")), shortStore(t))
	request := h.helperRequest("test.new1280.fits", "play_map")
	request.Executables = map[string]string{"helper": exe}
	finished := h.runToEnd(request)
	if finished.State != Succeeded {
		t.Fatalf("state = %s (%s)", finished.State, finished.Error)
	}
	if got, want := tempReported(t, h, finished.ID), h.service.Store().layout(finished.ID).Temp; got != want {
		t.Errorf("TMPDIR = %q, want the job's own %q: a path that fits is not rewritten", got, want)
	}
}

func TestADeepEnginePathGetsAShortTempAndTheWholeMapName(t *testing.T) {
	exe := limitedEngine(t)
	runtimeDir := shortDir(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	name := "new310-sealed-with-a-longer-name"
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.deep", playAction(name)), deepStore(t, 150))
	request := h.helperRequest("test.new1280.deep", "play_map")
	request.Executables = map[string]string{"helper": exe}
	finished := h.runToEnd(request)
	if finished.State != Succeeded {
		t.Fatalf("state = %s (%s)", finished.State, finished.Error)
	}
	own := h.service.Store().layout(finished.ID).Temp
	if len(own) < 180 {
		t.Fatalf("the test's own temp is only %d characters: it does not exercise a deep path", len(own))
	}
	got := tempReported(t, h, finished.ID)
	if got == own || len(got) > 60 || filepath.Dir(got) != runtimeDir {
		t.Errorf("TMPDIR = %q, want a short link in %s", got, runtimeDir)
	}

	// What the engine would count, with the program path the AppImage gives it
	// under that TMPDIR, is inside its 255.
	argv := finished.Command.Args
	if line := commandLineLength(argv0Under(exe, true, got), argv); line > 255 {
		t.Errorf("the command line is %d characters, over the engine's 255", line)
	}
	// The map reaches the engine whole, and the base directory is the working
	// directory rather than a folder path.
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "+map "+name+" -basedir . -game auto-pigeon -condebug") {
		t.Errorf("argv = %q, want the full map name and a relative base directory", joined)
	}
	// The record says the TMPDIR the engine actually had.
	var recorded string
	for _, entry := range finished.Command.Env {
		if entry.Name == "TMPDIR" {
			recorded = entry.Value
		}
	}
	if recorded != got {
		t.Errorf("recorded TMPDIR %q, the engine had %q", recorded, got)
	}
	// The link is removed with the job; what it pointed at is the job's own.
	waitGone(t, got)
}

func TestAnEngineLineThatCannotFitIsRefusedByNameBeforeItStarts(t *testing.T) {
	exe := limitedEngine(t)
	runtimeDir := shortDir(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	long := "m" + strings.Repeat("x", 230)
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.refuse", playAction(long)), shortStore(t))
	request := h.helperRequest("test.new1280.refuse", "play_map")
	request.Executables = map[string]string{"helper": exe}
	finished := h.runToEnd(request)

	if finished.State != Failed {
		t.Fatalf("state = %s, want failed: a cut map name must never be started", finished.State)
	}
	if finished.FailureClass != failure.CommandLineTooLong {
		t.Errorf("failure class = %q, want %q", finished.FailureClass, failure.CommandLineTooLong)
	}
	for _, want := range []string{"255", "command line", "shorter map name", long} {
		if !strings.Contains(finished.Error, want) {
			t.Errorf("the refusal %q does not mention %q", finished.Error, want)
		}
	}
	if finished.ExitCode != nil {
		t.Errorf("exit code %v: the engine must not have been started", *finished.ExitCode)
	}
	if entries, _ := os.ReadDir(runtimeDir); len(entries) != 0 {
		t.Errorf("a short link was left behind: %v", entries)
	}
}

func TestAnEngineNobodyMeasuredIsNotHeldToAGuessedLimit(t *testing.T) {
	exe := limitedEngine(t)
	delete(commandLineLimits, "test-engine")
	long := "m" + strings.Repeat("x", 230)
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.unmeasured", playAction(long)), shortStore(t))
	request := h.helperRequest("test.new1280.unmeasured", "play_map")
	request.Executables = map[string]string{"helper": exe}
	if finished := h.runToEnd(request); finished.State != Succeeded {
		t.Fatalf("state = %s (%s): an unmeasured engine must start as it always did", finished.State, finished.Error)
	}
}

func TestAProgramPathThatIsItselfTooLongIsRefusedAndNamed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX")
	}
	commandLineLimits["test-engine"] = 255
	t.Cleanup(func() { delete(commandLineLimits, "test-engine") })
	dir := filepath.Join(t.TempDir(), strings.Repeat("p", 120), strings.Repeat("q", 120))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "vkquake")
	if err := os.Symlink(helperPath(t), exe); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, fixtureEngineProfile(t, "test.new1280.longpath", playAction("start")))
	request := h.helperRequest("test.new1280.longpath", "play_map")
	request.Executables = map[string]string{"helper": exe}
	finished := h.runToEnd(request)
	if finished.State != Failed || finished.FailureClass != failure.CommandLineTooLong {
		t.Fatalf("state %s class %q (%s)", finished.State, finished.FailureClass, finished.Error)
	}
	if !strings.Contains(finished.Error, "Move the program to a folder with a shorter path") {
		t.Errorf("the refusal does not say what to do: %q", finished.Error)
	}
}

func TestTheShortTempFallsBackToTheSystemTempWithoutARuntimeDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX")
	}
	fallback := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", fallback)
	target := t.TempDir()
	link, release, err := shortTemp(target)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(link) != fallback {
		t.Errorf("link %s is not in %s", link, fallback)
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != want {
		t.Errorf("link resolves to %q, want %q", resolved, want)
	}
	release()
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("release left the link: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("release removed what the link pointed at: %v", err)
	}
}
