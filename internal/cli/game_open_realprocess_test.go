//go:build !windows

package cli

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakintent"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/web"
)

// AUCOM #27 (NEW_1341), with real processes: the built Companion serves, the
// built Companion's own `game open` is run as the operating system's handler
// would run it, and the "browser" is a program on PATH that appends one line to
// a file every time it is started. The count of those lines is the number of
// browsers the link started — the measurement the in-process spy approximates.
//
// Every process has a task-owned HOME and XDG_* and the spy's PATH, so nothing
// here can reach this machine's profile, handler registration or browser.

// realProcessMachine is one disposable user machine: a home, the Companion's
// program, and spies for every program that opens a page.
type realProcessMachine struct {
	t       *testing.T
	home    string
	program string
	spies   string
	log     string
}

func newRealProcessMachine(t *testing.T) *realProcessMachine {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the browser spy is a shell script on PATH")
	}
	program := fixtureRelease(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &realProcessMachine{t: t, home: filepath.Join(base, "home"), spies: filepath.Join(base, "spies"),
		program: filepath.Join(base, "companion"), log: filepath.Join(base, "browser-starts.log")}
	for _, dir := range []string{m.home, m.spies} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(m.program, program, 0o755); err != nil {
		t.Fatal(err)
	}
	// Every program that opens a page: what web.OpenBrowser runs on each
	// platform, and the browsers a desktop would hand a URL to.
	script := "#!/bin/sh\necho \"$(basename \"$0\") $*\" >> " + m.log + "\n"
	for _, name := range []string{"xdg-open", "open", "google-chrome", "chromium", "firefox", "sensible-browser", "x-www-browser"} {
		if err := os.WriteFile(filepath.Join(m.spies, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return m
}

func (m *realProcessMachine) configDir() string {
	return filepath.Join(m.home, "config", "auto-pigeon-companion")
}

func (m *realProcessMachine) environment() []string {
	var kept []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(strings.ToUpper(entry), "=")
		switch {
		case strings.HasPrefix(name, "AUCOM_"), strings.HasPrefix(name, "XDG_"), name == "HOME", name == "PATH",
			name == "DISPLAY", name == "BROWSER", name == "WAYLAND_DISPLAY":
		default:
			kept = append(kept, entry)
		}
	}

	return append(kept,
		"HOME="+m.home, "XDG_CONFIG_HOME="+filepath.Join(m.home, "config"), "XDG_DATA_HOME="+filepath.Join(m.home, "data"),
		"XDG_CACHE_HOME="+filepath.Join(m.home, "cache"), "AUCOM_MANAGED_TOOLS=off",
		// The spies first, then only what the program itself needs; a real
		// browser further down the PATH is still never reached by name because
		// every opener the program asks for is a spy.
		"PATH="+m.spies+string(os.PathListSeparator)+"/usr/bin:/bin")
}

// command is `companion --config <task-owned config> <args>`.
func (m *realProcessMachine) command(args ...string) *exec.Cmd {
	command := exec.Command(m.program, append([]string{"--config", filepath.Join(m.configDir(), "config.json")}, args...)...)
	command.Env = m.environment()
	command.Dir = m.home

	return command
}

func (m *realProcessMachine) browserStarts() []string {
	raw, err := os.ReadFile(m.log)
	if err != nil {
		return nil
	}

	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// gameOpen runs the real `companion game open <link>` and returns its output.
func (m *realProcessMachine) gameOpen(args ...string) (string, int) {
	m.t.Helper()
	command := m.command(append([]string{"game", "open"}, args...)...)
	done := make(chan struct{})
	var output []byte
	var err error
	go func() { output, err = command.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = command.Process.Kill()
		m.t.Fatalf("game open did not return: %s", output)
	}
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		m.t.Fatal(err)
	}

	return string(output), code
}

// served attaches to the Companion this machine runs, as the helpers of the
// in-process tests do, from the files it publishes.
func (m *realProcessMachine) served(address string) *servedCompanion {
	m.t.Helper()
	token, err := web.ReadToken(web.TokenPath(m.configDir()))
	if err != nil {
		m.t.Fatal(err)
	}

	return &servedCompanion{t: m.t, env: &Env{ConfigPath: filepath.Join(m.configDir(), "config.json")}, address: address, token: token}
}

// waitFor polls until condition holds, never past the limit.
func waitFor(t *testing.T, what string, limit time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestGameOpenDeliversToARealRunningCompanionAndStartsNoBrowser(t *testing.T) {
	machine := newRealProcessMachine(t)

	// A real Companion, in server mode, on a port of its own.
	port := freePort(t)
	address := "127.0.0.1:" + strconv.Itoa(port)
	serve := machine.command("serve", "--port", strconv.Itoa(port))
	logFile, err := os.Create(filepath.Join(t.TempDir(), "serve.log"))
	if err != nil {
		t.Fatal(err)
	}
	serve.Stdout, serve.Stderr = logFile, logFile
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = serve.Process.Kill()
		_ = serve.Wait()
		if t.Failed() {
			raw, _ := os.ReadFile(logFile.Name())
			t.Logf("serve said:\n%s", raw)
		}
	})
	waitFor(t, "the Companion to answer", 30*time.Second, func() bool {
		token, err := web.ReadToken(web.TokenPath(machine.configDir()))
		if err != nil {
			return false
		}
		request, _ := http.NewRequest(http.MethodGet, "http://"+address+"/api/status", nil)
		request.Header.Set("X-AUCOM-Token", token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return false
		}
		response.Body.Close()

		return response.StatusCode == http.StatusOK
	})
	served := machine.served(address)
	t.Logf("native process: pid %d, %s serve --port %d, HOME %s", serve.Process.Pid, filepath.Base(machine.program), port, machine.home)

	link := leakLink(strings.Repeat("7", 32))

	// 1. A page is open: delivered, and the machine starts no browser.
	page := served.lease()
	out, code := machine.gameOpen(link)
	t.Logf("game open (page open): exit %d\n%s", code, out)
	if code != 0 || !strings.Contains(out, "delivered to the running Companion") {
		t.Fatalf("with a page open: exit %d, output %q", code, out)
	}
	if starts := machine.browserStarts(); len(starts) != 0 {
		t.Fatalf("browser starts with a page open = %d, want 0: %v", len(starts), starts)
	}
	if ids := pendingLeakRequests(t, served); len(ids) != 1 {
		t.Fatalf("the running Companion holds %v, want exactly one request", ids)
	}

	// 2. The same link again: still delivered, still no browser, still one request.
	out, code = machine.gameOpen(link)
	if code != 0 || !strings.Contains(out, "delivered to the running Companion") || len(machine.browserStarts()) != 0 {
		t.Fatalf("the repeated delivery: exit %d, output %q, starts %v", code, out, machine.browserStarts())
	}
	if ids := pendingLeakRequests(t, served); len(ids) != 1 {
		t.Fatalf("a repeated delivery left %v pending", ids)
	}

	// 3. A refused link: refused, nothing started, nothing recorded.
	out, code = machine.gameOpen(link + "&then=https://example.test")
	if code == 0 || len(machine.browserStarts()) != 0 || len(pendingLeakRequests(t, served)) != 1 {
		t.Fatalf("a refused link: exit %d, output %q, starts %v", code, out, machine.browserStarts())
	}

	// 4. The page is closed: nobody to deliver to, so the link goes to the
	// user's default browser — exactly one start, of the Companion's page.
	page.Close()
	waitFor(t, "the closed page's lease to be released", 15*time.Second, func() bool { return served.leases() == 0 })
	out, code = machine.gameOpen(leakLink(strings.Repeat("8", 32)))
	t.Logf("game open (no page): exit %d\n%s", code, out)
	if code != 0 || strings.Contains(out, "delivered to the running Companion") {
		t.Fatalf("with no page open: exit %d, output %q", code, out)
	}
	waitFor(t, "the default browser to be started once", 10*time.Second, func() bool { return len(machine.browserStarts()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	starts := machine.browserStarts()
	want := fmt.Sprintf("http://%s/#build", address)
	if len(starts) != 1 || !strings.HasSuffix(starts[0], want) {
		t.Fatalf("browser starts with no page = %v, want exactly one for %s", starts, want)
	}
}

// Nothing running at all: the supported cold start. The program the link started
// starts the Companion, which opens the page in the user's default browser —
// once — and the link waits for it.
func TestGameOpenColdStartsTheCompanionAndOpensTheDefaultBrowserOnce(t *testing.T) {
	machine := newRealProcessMachine(t)
	link := leakLink(strings.Repeat("6", 32))

	out, code := machine.gameOpen(link)
	t.Logf("game open (nothing running): exit %d\n%s", code, out)
	if code != 0 || !strings.Contains(out, "starting the Companion to show this leak test") {
		t.Fatalf("cold start: exit %d, output %q", code, out)
	}
	// The Companion it started is its own process, ours to stop.
	t.Cleanup(func() {
		token, err := web.ReadToken(web.TokenPath(machine.configDir()))
		address, aerr := web.ReadURL(web.URLPath(machine.configDir()))
		if err != nil || aerr != nil {
			return
		}
		request, _ := http.NewRequest(http.MethodPost, strings.TrimRight(address, "/")+"/api/lifecycle/quit", strings.NewReader(`{"cancel_active":true}`))
		request.Header.Set("X-AUCOM-Token", token)
		request.Header.Set("Content-Type", "application/json")
		if response, err := http.DefaultClient.Do(request); err == nil {
			response.Body.Close()
		}
	})
	waitFor(t, "the started Companion to open the default browser", 30*time.Second, func() bool { return len(machine.browserStarts()) >= 1 })
	time.Sleep(500 * time.Millisecond)
	if starts := machine.browserStarts(); len(starts) != 1 || !strings.Contains(starts[0], "/#build") {
		t.Fatalf("browser starts after a cold start = %v, want exactly one, of the Build page", starts)
	}
	if ids := leakRequestsIn(t, machine.configDir()); len(ids) != 1 {
		t.Fatalf("the link waiting for the started Companion: %v", ids)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	return listener.Addr().(*net.TCPAddr).Port
}

func leakRequestsIn(t *testing.T, configDir string) []string {
	t.Helper()
	list, err := leakintent.List(leakintent.Path(configDir), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, item := range list {
		ids = append(ids, item.Request.RequestID)
	}

	return ids
}
