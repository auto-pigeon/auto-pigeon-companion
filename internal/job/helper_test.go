package job

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// A hermetic tool, and why it is this test binary.
//
// Every fixture in this package needs a real program: a real fork, a real exit
// status, real pipes, a real process group. A fake that returns canned bytes
// would leave the only interesting parts — the ones that go wrong on somebody
// else's machine — untested.
//
// Shipping a compiled program in the repository is out of the question, and
// building one at test time needs a toolchain and six platforms' worth of
// spelling. So the test binary re-executes itself: `go test` already produced
// an executable for this platform, and os.Args[0] is its path.
//
// It is selected by an *argument*, not an environment variable, because the
// executor deliberately does not pass its own environment to a job. That is the
// property under test, so the test cannot rely on breaking it.

const helperFlag = "-aucom-test-helper"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == helperFlag {
		os.Exit(helperMain(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// helperMain is the fake tool. Each mode exists for one fixture.
func helperMain(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "helper: no mode")
		return 2
	}
	mode, rest := args[0], args[1:]
	switch mode {
	case "echo":
		fmt.Println(strings.Join(rest, " "))
	case "argv":
		// One argument per line, so a test can assert on exactly what argv the
		// process received rather than on a re-joined string.
		for _, arg := range rest {
			fmt.Println(arg)
		}
	case "exit":
		code, _ := strconv.Atoi(rest[0])
		fmt.Println("about to exit", code)
		return code
	case "stderr":
		fmt.Fprintln(os.Stderr, strings.Join(rest, " "))
	case "stderr-exit":
		// A line on stderr, then an exit status: a program that crashed on its
		// way out after saying so.
		code, _ := strconv.Atoi(rest[0])
		fmt.Fprintln(os.Stderr, strings.Join(rest[1:], " "))
		return code
	case "flood":
		count, _ := strconv.Atoi(rest[0])
		line := strings.Repeat("x", 99) + "\n"
		for written := 0; written < count; written += len(line) {
			os.Stdout.WriteString(line)
		}
	case "flood-stderr":
		count, _ := strconv.Atoi(rest[0])
		// 'z' appears nowhere in the elision marker, so a test looking for one
		// stream's letter in another stream's log cannot be fooled by the
		// marker's own prose. Same reason for 'q' below.
		line := strings.Repeat("z", 99) + "\n"
		for written := 0; written < count; written += len(line) {
			os.Stderr.WriteString(line)
		}
	case "flood-both":
		// Interleaved, so the two captures are genuinely concurrent rather than
		// one after the other. `count` is the total across both streams.
		count, _ := strconv.Atoi(rest[0])
		out := strings.Repeat("q", 99) + "\n"
		err := strings.Repeat("z", 99) + "\n"
		for written := 0; written < count; written += len(out) + len(err) {
			os.Stdout.WriteString(out)
			os.Stderr.WriteString(err)
		}
	case "flood-unbroken":
		// Not one newline anywhere. The line splitter has to bound `partial`
		// itself rather than relying on the program to end a line.
		count, _ := strconv.Atoi(rest[0])
		block := strings.Repeat("u", 64<<10)
		for written := 0; written < count; written += len(block) {
			os.Stdout.WriteString(block)
		}
	case "flood-slow":
		// Bytes, then a pause, repeatedly: output that crosses the head/tail
		// boundary and the tail's compaction point while the reader is idle
		// between chunks, rather than in one burst the runtime may coalesce.
		count, _ := strconv.Atoi(rest[0])
		pause, _ := strconv.Atoi(rest[1])
		line := strings.Repeat("s", 99) + "\n"
		burst := (count / 16) + len(line)
		for written := 0; written < count; {
			for end := written + burst; written < end; written += len(line) {
				os.Stdout.WriteString(line)
			}
			os.Stdout.Sync()
			time.Sleep(time.Duration(pause) * time.Millisecond)
		}
	case "defiant":
		// `defiant <seconds> <depth>`: ignore SIGTERM, and start one of these
		// at depth-1 that does the same. Depth 2 is a leader, a child and a
		// grandchild, none of which leaves voluntarily — which is the tree the
		// executor's forceful pass exists for, and the one a `kill(pid)` on the
		// leader alone would leave running.
		seconds := rest[0]
		ignoreTermination()
		depth := 0
		if len(rest) > 1 {
			depth, _ = strconv.Atoi(rest[1])
		}
		if depth > 0 {
			child := exec.Command(os.Args[0], helperFlag, "defiant", seconds, strconv.Itoa(depth-1))
			child.Stdout = os.Stdout
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		fmt.Println("defiant", os.Getpid(), depth)
		os.Stdout.Sync()
		wait, _ := strconv.Atoi(seconds)
		time.Sleep(time.Duration(wait) * time.Second)
		fmt.Println("defiant-finished", os.Getpid())
	case "invalid-utf8":
		// A truncated multi-byte sequence, a lone continuation byte, and an
		// ANSI escape that would repaint the reader's terminal.
		os.Stdout.Write([]byte{'s', 't', 'a', 'r', 't', ' ', 0xff, 0xfe, 0x80, ' ', 0x1b, '[', '2', 'J', ' ', 'e', 'n', 'd', '\n'})
	case "resources":
		// `resources <MiB> <burn-ms> <workers> <quiet-ms> [child]`: touch a
		// known block of memory, keep `workers` goroutines busy, then say
		// nothing for `quiet-ms` and exit — the live helper of NEW_365's
		// sampler tests. With `child`, a second copy (no child) does the same
		// at the same time, so the tree has two members.
		mib, _ := strconv.Atoi(rest[0])
		burn, _ := strconv.Atoi(rest[1])
		workers, _ := strconv.Atoi(rest[2])
		quiet, _ := strconv.Atoi(rest[3])
		var child *exec.Cmd
		if len(rest) > 4 && rest[4] == "child" {
			child = exec.Command(os.Args[0], helperFlag, "resources", rest[0], rest[1], rest[2], rest[3])
			child.Stdout = os.Stdout
			if err := child.Start(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			fmt.Println("child", child.Process.Pid)
		}
		block := make([]byte, mib<<20)
		for i := 0; i < len(block); i += 4096 {
			block[i] = byte(i)
		}
		fmt.Println("allocated", mib, os.Getpid())
		os.Stdout.Sync()
		stop := time.Now().Add(time.Duration(burn) * time.Millisecond)
		var group sync.WaitGroup
		for w := 0; w < workers; w++ {
			group.Add(1)
			go func() {
				defer group.Done()
				x := 1
				for time.Now().Before(stop) {
					for k := 0; k < 100000; k++ {
						x = x*31 + k
					}
				}
				_ = x
			}()
		}
		group.Wait()
		fmt.Println("burned")
		os.Stdout.Sync()
		time.Sleep(time.Duration(quiet) * time.Millisecond)
		fmt.Println("done", block[4096])
		if child != nil {
			_ = child.Wait()
		}
	case "cr":
		// CR-rewritten progress with no newline, then a pause, then CRLF.
		os.Stdout.WriteString("start\n[ 10%] a\r[ 20%] b\r[ 30%] c")
		os.Stdout.Sync()
		time.Sleep(1500 * time.Millisecond)
		os.Stdout.WriteString("\r\nend\r\n")
	case "progress":
		// EricW's VIS, in miniature: phases, CR-rewritten percentages, a pause.
		os.Stdout.WriteString("Calculating Base Vis:\n[  0%]  ...\r[ 50%]  ...\r[100%] time elapsed: 00:00:00\n")
		os.Stdout.WriteString("Calculating Full Vis:\n[ 12%]  ...")
		os.Stdout.Sync()
		pause, _ := strconv.Atoi(rest[0])
		time.Sleep(time.Duration(pause) * time.Millisecond)
		os.Stdout.WriteString("\r[100%] time elapsed: 00:00:01\n")
	case "sleep":
		seconds, _ := strconv.Atoi(rest[0])
		fmt.Println("sleeping")
		os.Stdout.Sync()
		time.Sleep(time.Duration(seconds) * time.Second)
		fmt.Println("woke")
	case "write":
		if err := os.MkdirAll(filepath.Dir(rest[0]), 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.WriteFile(rest[0], []byte(strings.Join(rest[1:], " ")), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("wrote", rest[0])
	case "symlink":
		// rest[0] is the link to create, rest[1] what it points at.
		_ = os.MkdirAll(filepath.Dir(rest[0]), 0o700)
		if err := os.Symlink(rest[1], rest[0]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("linked")
	case "spawn":
		// A grandchild that outlives this process and keeps the output pipe
		// open. The classic way a supervisor hangs forever on a finished job.
		seconds := rest[0]
		child := exec.Command(os.Args[0], helperFlag, "sleep", seconds)
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("spawned", child.Process.Pid)
		os.Stdout.Sync()
	case "sidecar":
		// `sidecar <log> <delay-ms> <lines> <pause-ms> <exit> [fatal words…]`:
		// EricW's shape on Windows — nothing on stdout, every line in a
		// transcript beside the outputs, created only once the tool gets going,
		// and on failure a last fatal line before a non-zero exit.
		delay, _ := strconv.Atoi(rest[1])
		lines, _ := strconv.Atoi(rest[2])
		pause, _ := strconv.Atoi(rest[3])
		code, _ := strconv.Atoi(rest[4])
		time.Sleep(time.Duration(delay) * time.Millisecond)
		log, err := os.Create(rest[0])
		if err != nil {
			return 3
		}
		defer log.Close()
		for i := 1; i <= lines; i++ {
			fmt.Fprintf(log, "sidecar line %d\n", i)
			_ = log.Sync()
			time.Sleep(time.Duration(pause) * time.Millisecond)
		}
		if len(rest) > 5 {
			fmt.Fprintf(log, "%s\n", strings.Join(rest[5:], " "))
			_ = log.Sync()
		}
		return code
	case "stdout-slow":
		// `stdout-slow <lines> <pause-ms>`: a tool that only prints.
		lines, _ := strconv.Atoi(rest[0])
		pause, _ := strconv.Atoi(rest[1])
		for i := 1; i <= lines; i++ {
			fmt.Printf("stdout line %d\n", i)
			os.Stdout.Sync()
			time.Sleep(time.Duration(pause) * time.Millisecond)
		}
	case "sidecar-rewrite":
		// `sidecar-rewrite <log> <pause-ms>`: a long log, then the same file
		// rewritten shorter — a second run in the same place, a rotation.
		pause, _ := strconv.Atoi(rest[1])
		_ = os.WriteFile(rest[0], []byte(strings.Repeat("first pass line\n", 40)), 0o600)
		time.Sleep(time.Duration(pause) * time.Millisecond)
		_ = os.WriteFile(rest[0], []byte("second pass\n"), 0o600)
		time.Sleep(time.Duration(pause) * time.Millisecond)
	case "engine-session":
		// `engine-session [wait-seconds]`: what vkQuake does in a session, in
		// miniature (NEW_1280). It writes its console log and screenshots under
		// its HOME — which is where SDL's preference path puts them on Linux —
		// plus things nobody declared (a config, a cache, a planted link), says
		// what TMPDIR it was given, and optionally stays up until stopped.
		home := os.Getenv("HOME")
		data := filepath.Join(home, ".local", "share", "vkQuake")
		_ = os.MkdirAll(filepath.Join(data, "auto-pigeon"), 0o700)
		_ = os.MkdirAll(filepath.Join(home, ".cache", "mesa_shader_cache"), 0o700)
		_ = os.WriteFile(filepath.Join(data, "qconsole.log"), []byte("Command line: engine\nConsole initialized.\nHost_Error: the map is missing\n"), 0o600)
		_ = os.WriteFile(filepath.Join(data, "vkquake0000.png"), []byte("png-0"), 0o600)
		_ = os.WriteFile(filepath.Join(data, "vkquake0001.png"), []byte("png-1"), 0o600)
		_ = os.WriteFile(filepath.Join(data, "auto-pigeon", "vkquake0002.png"), []byte("png-2"), 0o600)
		_ = os.WriteFile(filepath.Join(data, "vkQuake.cfg"), []byte("bind w +forward\n"), 0o600)
		_ = os.WriteFile(filepath.Join(home, ".cache", "mesa_shader_cache", "index"), []byte("cache"), 0o600)
		_ = os.Symlink("/etc/hostname", filepath.Join(data, "vkquake0009.png"))
		fmt.Println("TMPDIR=" + os.Getenv("TMPDIR"))
		os.Stdout.Sync()
		if len(rest) > 0 {
			seconds, _ := strconv.Atoi(rest[0])
			time.Sleep(time.Duration(seconds) * time.Second)
		}
	case "engine-session-big":
		// A console log longer than the bound on a published file, ending in a
		// line a reader needs.
		data := filepath.Join(os.Getenv("HOME"), ".local", "share", "vkQuake")
		_ = os.MkdirAll(data, 0o700)
		file, err := os.Create(filepath.Join(data, "qconsole.log"))
		if err != nil {
			return 1
		}
		block := []byte(strings.Repeat("x", 1023) + "\n")
		for written := 0; written < 33<<20; written += len(block) {
			_, _ = file.Write(block)
		}
		_, _ = file.WriteString("THE LAST LINE\n")
		_ = file.Close()
	case "dump-env":
		for _, entry := range os.Environ() {
			fmt.Println(entry)
		}
	case "cwd":
		dir, _ := os.Getwd()
		fmt.Println(dir)
	case "barrier":
		// A compiler held at a barrier: a leader and one child in the job's
		// process group, both waiting for a `release` file in the working
		// directory. The leader writes `ready` — "<leader pid> <child pid>" —
		// once both exist, so a test synchronises on a file, not on a sleep.
		child := exec.Command(os.Args[0], helperFlag, "barrier-child")
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		ready := fmt.Sprintf("%d %d\n", os.Getpid(), child.Process.Pid)
		if err := os.WriteFile("ready.tmp", []byte(ready), 0o600); err != nil || os.Rename("ready.tmp", "ready") != nil {
			return 1
		}
		fmt.Println("held at the barrier")
		os.Stdout.Sync()
		waitForFile("release")
		_ = child.Wait()
		fmt.Println("released")
	case "barrier-child":
		waitForFile("release")
	case "supervise":
		return superviseMain(rest)
	default:
		fmt.Fprintln(os.Stderr, "helper: unknown mode", mode)
		return 2
	}
	return 0
}

// helperPath is the program a fixture profile is pointed at.
func helperPath(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatalf("locating the test binary: %v", err)
	}
	return path
}

// fixtureAction is one action of the fixture tool profile, as a JSON fragment.
type fixtureAction struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Executable  string           `json:"executable"`
	Args        []any            `json:"args,omitempty"`
	WorkingDir  map[string]any   `json:"working_dir,omitempty"`
	Inputs      []map[string]any `json:"inputs,omitempty"`
	Outputs     []map[string]any `json:"outputs,omitempty"`
	Options     []map[string]any `json:"options,omitempty"`
	Diagnostics []map[string]any `json:"diagnostics,omitempty"`
	Roots       []map[string]any `json:"roots,omitempty"`
	Environment map[string]any   `json:"environment,omitempty"`
	SessionRole string           `json:"session_role,omitempty"`
	Timeout     int              `json:"timeout_seconds,omitempty"`
	SuccessCode []int            `json:"success_exit_codes,omitempty"`
}

// fixtureProfile builds a valid, user-authored tool profile around the helper.
//
// Built as JSON and decoded through profile.Decode, not constructed as Go
// values: a fixture that skipped the decoder would be testing a path no
// document takes.
func fixtureProfile(t *testing.T, id string, actions ...fixtureAction) []byte {
	t.Helper()
	document := map[string]any{
		"schema_version": "aucom.profile/1.0",
		"kind":           "tool",
		"id":             id,
		"version":        "1.0.0",
		"name":           "Executor test tool",
		"summary":        "A fixture profile that runs the test binary as an external program.",
		"publisher":      map[string]any{"name": "Auto-Pigeon tests"},
		"license":        map[string]any{"spdx": "MIT", "name": "MIT"},
		"tool_version":   "0.0.0-fixture",
		"platforms": []map[string]any{
			{"platform": map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH}, "status": "supported"},
		},
		"acquisition": []map[string]any{
			{"mode": "user_path", "title": "Point at a copy you already have", "hint": "choose the test binary"},
		},
		"executables": []map[string]any{
			{"name": "helper", "title": "The fixture program", "file": "helper{platform.exe_suffix}"},
		},
		"actions": actions,
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encoding the fixture profile: %v", err)
	}
	return encoded
}

// writeProfile puts a fixture profile in a catalog directory.
func writeProfile(t *testing.T, dir string, document []byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("creating %s: %v", dir, err)
	}
	name := filepath.Join(dir, "fixture.tool.json")
	if err := os.WriteFile(name, document, 0o600); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}
}

// harness is a service wired to temporary directories, with the fixture profile
// installed and granted.
type harness struct {
	t        *testing.T
	service  *Service
	store    *Store
	dir      string
	profiles string
	grant    *grantSource
	// cancel stops the context the service was started with, which is what a
	// test uses to stand in for the Companion shutting down.
	cancel context.CancelFunc
}

// grantSource stands in for the binding store: it records that the fixture
// profile was reviewed, so profile.Authorize lets a `local` document run.
//
// A real grant, against the real digest, through the real Authorize. A harness
// that bypassed authorization would leave every fixture below testing a path
// that no profile a user installs can take.
type grantSource struct {
	bindings map[string]binding.LocalBinding
}

func (g *grantSource) lookup(profileID string) (binding.LocalBinding, bool) {
	local, found := g.bindings[profileID]
	return local, found
}

// grantEverything records the user having approved every permission a profile
// asks for.
func (g *grantSource) grantEverything(t *testing.T, entry CatalogEntry) {
	t.Helper()
	g.bindings[entry.Profile.Metadata().ID] = binding.LocalBinding{
		SchemaVersion: binding.SchemaVersion,
		ProfileID:     entry.Profile.Metadata().ID,
		ProfileDigest: entry.Digest,
		Trust:         entry.Trust,
		Grant: &profile.Grant{
			ProfileID: entry.Profile.Metadata().ID,
			Version:   entry.Profile.Metadata().Version,
			Digest:    entry.Digest,
			Trust:     entry.Trust,
			Granted:   profile.PermissionIDs(entry.Profile),
			GrantedAt: time.Now().UTC(),
		},
	}
}

func newHarness(t *testing.T, document []byte, options ...func(*Options)) *harness {
	t.Helper()
	dir := t.TempDir()
	profiles := filepath.Join(dir, "profiles")
	writeProfile(t, profiles, document)

	store, err := OpenStore(filepath.Join(dir, "jobs"))
	if err != nil {
		t.Fatalf("opening the store: %v", err)
	}
	catalog := NewCatalog(profiles)
	grants := &grantSource{bindings: map[string]binding.LocalBinding{}}
	entries, err := catalog.readDir()
	if err != nil {
		t.Fatalf("reading the fixture catalog: %v", err)
	}
	for _, entry := range entries {
		grants.grantEverything(t, entry)
	}

	opts := Options{
		Store:       store,
		Catalog:     catalog,
		Bindings:    grants.lookup,
		Concurrency: 2,
		Logf:        func(format string, args ...any) { t.Logf("service: "+format, args...) },
	}
	for _, apply := range options {
		apply(&opts)
	}
	service, err := NewService(opts)
	if err != nil {
		t.Fatalf("building the service: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := service.Start(ctx); err != nil {
		cancel()
		t.Fatalf("starting the service: %v", err)
	}
	t.Cleanup(func() {
		if err := service.Close(); err != nil {
			t.Errorf("closing the service: %v", err)
		}
		cancel()
	})
	return &harness{t: t, service: service, store: store, dir: dir, profiles: profiles, grant: grants, cancel: cancel}
}

// runToEnd submits a job and waits for it to finish.
func (h *harness) runToEnd(request Request) *Job {
	h.t.Helper()
	submitted, err := h.service.Submit(request)
	if err != nil {
		h.t.Fatalf("submitting: %v", err)
	}
	return h.waitFor(submitted.ID)
}

func (h *harness) waitFor(id string) *Job {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	finished, err := h.service.Wait(ctx, id)
	if err != nil {
		h.t.Fatalf("waiting for %s: %v", id, err)
	}
	return finished
}

func (h *harness) mustLog(id, stream string) string {
	h.t.Helper()
	data, err := h.service.Logs(id, stream, false)
	if err != nil {
		h.t.Fatalf("reading the %s log: %v", stream, err)
	}
	return string(data)
}

// helperRequest is the common shape: run the fixture action with the test
// binary as the tool.
func (h *harness) helperRequest(profileID, actionID string) Request {
	return Request{
		ProfileID:   profileID,
		ActionID:    actionID,
		Executables: map[string]string{"helper": helperPath(h.t)},
	}
}

// waitForState blocks until a job reaches a state, or the test's patience runs
// out. Polling the store rather than an in-memory signal is deliberate: it is
// the same thing a second process sees.
func waitForState(t *testing.T, h *harness, id string, want State) *Job {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		j, err := h.service.Get(id)
		if err == nil {
			if j.State == want {
				return j
			}
			if j.State.Terminal() {
				t.Fatalf("job %s reached %s before %s (error: %s)", id, j.State, want, j.Error)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	j, _ := h.service.Get(id)
	if j != nil {
		t.Fatalf("job %s was still %s after 30s, waiting for %s", id, j.State, want)
	}
	t.Fatalf("job %s never appeared, waiting for %s", id, want)
	return nil
}

// fixtureEngineProfile builds an engine profile around the helper.
//
// Engine rather than tool because `{runtime.*}` — the values a user types into
// a box, and the only place an arbitrary string reaches an argument array — is
// an engine-only namespace. The injection fixtures need that path, and a tool
// profile that tried to use it would be refused by the validator.
func fixtureEngineProfile(t *testing.T, id string, actions ...fixtureAction) []byte {
	t.Helper()
	document := map[string]any{
		"schema_version": "aucom.profile/1.0",
		"kind":           "engine",
		"id":             id,
		"version":        "1.0.0",
		"name":           "Executor test engine",
		"summary":        "A fixture engine profile that runs the test binary as an external program.",
		"publisher":      map[string]any{"name": "Auto-Pigeon tests"},
		"license":        map[string]any{"spdx": "MIT", "name": "MIT"},
		"game_profile":   map[string]any{"slug": "quake1", "engine_family": "quake1"},
		"runtime":        "test-engine",
		"engine_version": "0.0.0-fixture",
		"platforms": []map[string]any{
			{"platform": map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH}, "status": "supported"},
		},
		"acquisition": []map[string]any{
			{"mode": "user_path", "title": "Point at an engine you already have", "hint": "choose the test binary"},
		},
		"executables": []map[string]any{
			{"name": "helper", "title": "The fixture program", "file": "helper{platform.exe_suffix}"},
		},
		"actions": actions,
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encoding the fixture engine profile: %v", err)
	}
	return encoded
}
