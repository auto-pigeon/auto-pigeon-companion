package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/enginefixture"
)

// The Build & Run journey, in a real browser, against the real page.
//
// It shares the apparatus `browser_test.go` documents — the real server with
// one extra same-origin script appended — and drives the five steps, the
// Activity drawer, the invalidation messages, the leak check and the
// compiler-refusal path. `testdata/playjourney.js` is the driver.
//
// It skips without a Chrome-family browser, for the reason the other one does:
// the API journey in play_test.go has already run, and reporting the absence of
// a browser as a defect in the Companion would be reporting the wrong thing.

// playDriveHandler is driveHandler plus the one control the refusal path needs:
// a way to make the fixture backend serve a bundle it could not complete,
// halfway through the journey.
type playDriveHandler struct {
	// statusDelay holds back /api/status, as a slow machine does (#59).
	statusDelay time.Duration

	*driveHandler
	backend *fixtureBackend
	// shots is nil unless AUCOM_JOURNEY_SCREENSHOTS is set; see screenshot_test.go.
	shots *screenshotter
	// controls are a journey's own levers, by path: what a person cannot do
	// from the page, such as the coordinator's next step.
	controls map[string]func()
}

func (d *playDriveHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/status" {
		time.Sleep(d.statusDelay)
	}
	if control, ok := d.controls[r.URL.Path]; ok {
		control()
		w.WriteHeader(http.StatusNoContent)

		return
	}
	if r.URL.Path == "/journey/snap" {
		var request struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		if d.shots != nil {
			if err := d.shots.snap(request.Name); err != nil {
				select {
				case d.logs <- "screenshot " + request.Name + " failed: " + err.Error():
				default:
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)

		return
	}
	if r.URL.Path == "/journey/catalog-fault" {
		// What the account's map list answers next: AUB's status and reason
		// code, or {status: 0} for the list again (NEW_363, NEW_360 F2).
		// `hold` keeps the refusal in the air until a later call with
		// `release`: an answer that lands after an account switch.
		var fault struct {
			Status  int    `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
			Hold    bool   `json:"hold"`
			Release bool   `json:"release"`
		}
		_ = json.NewDecoder(r.Body).Decode(&fault)
		d.backend.mu.Lock()
		if fault.Release {
			if d.backend.holdCatalog != nil {
				close(d.backend.holdCatalog)
				d.backend.holdCatalog = nil
			}
		} else {
			d.backend.catalogFault.status, d.backend.catalogFault.reason, d.backend.catalogFault.message =
				fault.Status, fault.Reason, fault.Message
			if fault.Hold {
				d.backend.holdCatalog = make(chan struct{})
			}
		}
		d.backend.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

		return
	}
	if r.URL.Path == "/journey/break-textures" {
		// The map is SAVED, and the new revision's textures are incomplete.
		//
		// A new revision rather than a swapped bundle, because a verified
		// bundle for a revision this machine already holds is reused offline —
		// correctly — and swapping the backend's answer under it would be
		// testing nothing. What this reproduces is the real case: somebody
		// declares a WAD the deployment does not send, saves, and comes
		// back to build.
		d.backend.asset.revision++
		d.backend.asset.revisionID = fmt.Sprintf("rev-%06d", d.backend.asset.revision)
		d.backend.textures = fixtureTextureBundle(
			d.backend.asset.assetID, d.backend.asset.revision, false)
		w.WriteHeader(http.StatusNoContent)

		return
	}
	d.driveHandler.ServeHTTP(w, r)
}

func TestBuildAndRunJourneyInABrowser(t *testing.T) {
	browser := findBrowser(t)
	if browser == "" {
		t.Skip("no Chrome-family browser on this machine; set AUCOM_TEST_BROWSER to name one")
	}
	for _, size := range []struct {
		name   string
		window string
		label  string
	}{
		// Both are the FULL journey. "A narrow window remains usable" is a
		// claim about whether somebody can finish the work in one, not about
		// whether the boxes line up.
		{"a desktop window", "1280,900", "desktop"},
		{"a narrow window", "420,900", "narrow"},
	} {
		t.Run(size.name, func(t *testing.T) {
			runPlayJourney(t, browser, size.window, size.label)
		})
	}
}

// Q2_020: the Quake II journey in a browser — the review of a packaged run,
// and the run accepted on the engine's word. The machine is prepared as the
// API journey's (playq2_test.go).
func TestBuildAndRunQuake2JourneyInABrowser(t *testing.T) {
	browser := findBrowser(t)
	if browser == "" {
		t.Skip("no Chrome-family browser on this machine; set AUCOM_TEST_BROWSER to name one")
	}
	m := newMachine(t)
	m.preparePlay(t)
	m.prepareQ2Play(t)
	drivePlayPage(t, m, browser, "1280,900", "quake2", "testdata/playq2journey.js", map[string]any{
		"pipeline_id": "aucom.fixture.q2-pipeline", "engine_id": enginefixture.ProfileQ2ID,
		"other_engine_id": "aucom.fixture.q1-engine", "other_pipeline_id": "aucom.fixture.pipeline",
	})
}

func runPlayJourney(t *testing.T, browser, window, label string) {
	m := newMachine(t)
	// The toolchain and the engine are approved and bound before the journey:
	// `TestFirstRunJourneyInABrowser` already drives that half through the
	// page, and repeating it here would make this test about something else.
	m.preparePlay(t)
	// NEW_330: a Quake II engine is installed beside the Quake 1 one, and a
	// Quake 1 build must not offer it.
	m.writeProfile(enginefixture.ProfileQ2ID+".json", enginefixture.ProfileQ2JSON)
	drivePlayPage(t, m, browser, window, label, "testdata/playjourney.js",
		map[string]any{"other_engine_id": enginefixture.ProfileQ2ID, "tool_path": mustExecutable(t)})
}

// drivePlayPage runs one driver script against the real page of a prepared
// machine, in a real browser, and reports each step it recorded.
func drivePlayPage(t *testing.T, m *machine, browser, window, label, driver string, overrides ...map[string]any) {
	drivePlayPageWith(t, m, browser, window, label, driver, nil, overrides...)
}

// drivePlayPageWith is drivePlayPage with a journey's own controls.
func drivePlayPageWith(t *testing.T, m *machine, browser, window, label, driver string, controls map[string]func(), overrides ...map[string]any) {
	script, err := os.ReadFile(driver)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{
		"email":       m.backend.email,
		"password":    "hunter2",
		"asset_id":    m.backend.asset.assetID,
		"revision_id": m.backend.asset.revisionID,
		"pipeline_id": "aucom.fixture.pipeline",
		"engine_id":   "aucom.fixture.q1-engine",
		"token":       m.backend.token,
		"aub_url":     m.backend.url(),
		"cache_dir":   m.assets,
		"api_token":   m.server.Token().Value(),
		"gallery":     m.backend.gallery,
	}
	for _, override := range overrides {
		for key, value := range override {
			values[key] = value
		}
	}
	settings, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}

	handler := &playDriveHandler{
		driveHandler: &driveHandler{
			server:  m.server,
			script:  script,
			config:  settings,
			reports: make(chan journeyReport, 1),
			logs:    make(chan string, 256),
		},
		backend:     m.backend,
		controls:    controls,
		statusDelay: m.statusDelay,
	}
	front := httptest.NewServer(handler)
	defer front.Close()

	profileDir, err := os.MkdirTemp("", "aucom-play-browser-")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	arguments := headlessArguments(window, profileDir)
	shotDir := os.Getenv(screenshotEnv)
	var toChromeR, toChromeW, fromChromeR, fromChromeW *os.File
	if shotDir != "" {
		if err = os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if toChromeR, toChromeW, err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
		if fromChromeR, fromChromeW, err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
		defer toChromeW.Close()
		defer fromChromeR.Close()
		arguments = append(arguments, "--remote-debugging-pipe")
		handler.shots = &screenshotter{
			pipe:   &cdpPipe{toCh: toChromeW, fromCh: bufio.NewReader(fromChromeR), origin: front.URL},
			dir:    shotDir,
			prefix: label,
		}
	}
	command := exec.CommandContext(ctx, browser, append(arguments, front.URL+"/")...)
	command.WaitDelay = browserWaitDelay
	if shotDir != "" {
		// fd 3 is what the browser reads, fd 4 what it writes.
		command.ExtraFiles = []*os.File{toChromeR, fromChromeW}
	}
	var browserOutput strings.Builder
	command.Stdout = &browserOutput
	command.Stderr = &browserOutput
	if err := command.Start(); err != nil {
		t.Skipf("could not start %s: %v", browser, err)
	}
	if shotDir != "" {
		toChromeR.Close()
		fromChromeW.Close()
	}
	defer stopBrowser(command, profileDir)

	var report journeyReport
	var lines []string
	deadline := time.After(4 * time.Minute)
collect:
	for {
		select {
		case report = <-handler.reports:
			break collect
		case line := <-handler.logs:
			lines = append(lines, line)
		case <-deadline:
			for _, line := range lines {
				t.Logf("driver: %s", line)
			}
			t.Fatalf("the browser never reported back. Browser output:\n%s", browserOutput.String())
		}
	}
	for {
		select {
		case line := <-handler.logs:
			lines = append(lines, line)

			continue
		default:
		}

		break
	}
	for _, line := range lines {
		t.Logf("driver: %s", line)
	}
	for _, step := range report.Steps {
		if step.OK {
			t.Logf("ok   %s — %s", step.Step, step.Detail)

			continue
		}
		t.Errorf("FAIL %s — %s", step.Step, step.Detail)
	}
	if report.Error != "" {
		t.Errorf("the journey stopped: %s", report.Error)
	}
	if len(report.Steps) == 0 {
		t.Fatalf("the driver reported no steps at all. Browser output:\n%s", browserOutput.String())
	}
	if handler.shots != nil {
		t.Logf("screenshots in %s: %s", shotDir, strings.Join(handler.shots.taken, ", "))
	}
}
