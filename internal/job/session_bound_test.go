package job

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// An engine session has no default time bound, and a tool still has one
// (NEW_1241, AUCOM #8).
//
// The default is an hour; these tests cannot wait one, so they shorten it
// through [Options.ToolTimeout] and play a helper that outlasts it several
// times over. The same helper is a tool in one test and an engine in the next,
// so what differs is the action's session role and nothing else.

const (
	shortToolDefault = 600 * time.Millisecond
	sessionLength    = 3 // seconds the helper stays up: five times the shortened default
)

// finishedLog records every job the service reports finished, which is the
// exact feed the incident hook (internal/incident JobHook) reads: it raises
// `aucom.job_failed` for a job in the Failed state and for nothing else.
type finishedLog struct {
	mu   sync.Mutex
	jobs []Job
}

func (f *finishedLog) hook(j *Job, _ string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs = append(f.jobs, *j.Clone())
}

func (f *finishedLog) failures() []Job {
	f.mu.Lock()
	defer f.mu.Unlock()
	var failed []Job
	for _, j := range f.jobs {
		if j.State == Failed {
			failed = append(failed, j)
		}
	}
	return failed
}

func (f *finishedLog) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.jobs)
}

// undeclared is a helper action that states no timeout of its own, which is
// what vkquake.engine.json does.
func undeclared(id string, args ...any) fixtureAction {
	action := modeAction(id, args...)
	action.Timeout = 0
	return action
}

func sessionHarness(t *testing.T, profileID string, role string, action fixtureAction, options ...func(*Options)) (*harness, *finishedLog) {
	t.Helper()
	finished := &finishedLog{}
	options = append([]func(*Options){func(o *Options) {
		o.ToolTimeout = shortToolDefault
		o.OnFinished = finished.hook
	}}, options...)
	if role == "" {
		return newHarness(t, fixtureProfile(t, profileID, action), options...), finished
	}
	return newHarness(t, fixtureEngineProfile(t, profileID, withSessionRole(action, role)), options...), finished
}

func TestAnInteractiveSessionOutlastsTheToolDefaultWithoutATimeoutOrAnIncident(t *testing.T) {
	// An engine action id fixes its session role (internal/profile's
	// requiredSessionRole), so each role is played through its own action.
	for _, kind := range []struct{ action, role string }{
		{"play_map", "client"},
		{"host_listen", "listen_server"},
		{"host_dedicated", "dedicated_server"},
	} {
		t.Run(kind.action, func(t *testing.T) {
			h, finished := sessionHarness(t, "test.session.play", kind.role, undeclared(kind.action, "sleep", "3"))

			started := time.Now()
			job := h.runToEnd(h.helperRequest("test.session.play", kind.action))
			elapsed := time.Since(started)

			if elapsed < 3*shortToolDefault {
				t.Fatalf("the session ended after %s: it should have run for the full %ds, past the %s tool default",
					elapsed, sessionLength, shortToolDefault)
			}
			if job.State != Succeeded {
				t.Fatalf("state = %s, want succeeded (error: %q)", job.State, job.Error)
			}
			if job.TimedOut {
				t.Error("a session that was never given a bound was recorded as timed out")
			}
			if job.ExitCode == nil || *job.ExitCode != 0 {
				t.Errorf("exit code = %v, want 0", job.ExitCode)
			}
			if log := h.mustLog(job.ID, "stdout"); !strings.Contains(log, "woke") {
				t.Errorf("stdout = %q: the session was cut off before it finished", log)
			}
			if failed := finished.failures(); len(failed) != 0 {
				t.Errorf("%d finished job(s) in the Failed state, so aucom.job_failed would be raised: %+v", len(failed), failed)
			}
			if finished.count() != 1 {
				t.Errorf("OnFinished was told about %d jobs, want 1", finished.count())
			}
		})
	}
}

func TestAToolWithNoDeclaredTimeoutStillExpiresAtTheDefault(t *testing.T) {
	h, finished := sessionHarness(t, "test.session.tool", "", undeclared("compile", "sleep", "60"))

	started := time.Now()
	job := h.runToEnd(h.helperRequest("test.session.tool", "compile"))
	elapsed := time.Since(started)

	if job.State != Failed || !job.TimedOut {
		t.Fatalf("state = %s, timed out = %v, want a failed, timed-out job (error: %q)", job.State, job.TimedOut, job.Error)
	}
	if !strings.Contains(job.Error, "did not finish within "+shortToolDefault.String()) {
		t.Errorf("error = %q, want it to name the %s default", job.Error, shortToolDefault)
	}
	if elapsed > 30*time.Second {
		t.Errorf("the default bound took %s to take effect", elapsed)
	}
	if got := len(finished.failures()); got != 1 {
		t.Errorf("%d failed job(s) reported, want the one timeout", got)
	}
}

// What an action says for itself is a number a user saw before approving, and
// it holds for a session too.
func TestASessionKeepsAnExplicitDeadlineItDeclared(t *testing.T) {
	action := undeclared("play_map", "sleep", "60")
	action.Timeout = 1
	h, finished := sessionHarness(t, "test.session.declared", "client", action)

	job := h.runToEnd(h.helperRequest("test.session.declared", "play_map"))

	if job.State != Failed || !job.TimedOut {
		t.Fatalf("state = %s, timed out = %v, want the declared one-second bound to hold (error: %q)", job.State, job.TimedOut, job.Error)
	}
	if !strings.Contains(job.Error, "did not finish within 1s") {
		t.Errorf("error = %q, want the declared bound named", job.Error)
	}
	if len(finished.failures()) != 1 {
		t.Errorf("want the declared timeout reported once, got %d", len(finished.failures()))
	}
}

// An operator's cap is a ceiling on what a document may ask for, and it is the
// only bound an undeclared session has.
func TestAnOperatorCapStillBoundsASessionThatDeclaresNothing(t *testing.T) {
	h, _ := sessionHarness(t, "test.session.capped", "client", undeclared("play_map", "sleep", "60"),
		func(o *Options) { o.MaxTimeout = 700 * time.Millisecond })

	job := h.runToEnd(h.helperRequest("test.session.capped", "play_map"))

	if job.State != Failed || !job.TimedOut {
		t.Fatalf("state = %s, timed out = %v, want the operator's cap to stop it (error: %q)", job.State, job.TimedOut, job.Error)
	}
}

func TestCancellingASessionPastTheToolDefaultIsACancelNotAFailure(t *testing.T) {
	h, finished := sessionHarness(t, "test.session.cancel", "listen_server", undeclared("host_listen", "sleep", "60"))

	submitted, err := h.service.Submit(h.helperRequest("test.session.cancel", "host_listen"))
	if err != nil {
		t.Fatal(err)
	}
	running := waitForState(t, h, submitted.ID, Running)
	// Past the tool default, and still running.
	time.Sleep(2 * shortToolDefault)
	if now, err := h.service.Get(submitted.ID); err != nil || now.State != Running {
		t.Fatalf("after %s the session is %v (error %v), want it still running", 2*shortToolDefault, now, err)
	}

	if _, err := h.service.Cancel(submitted.ID); err != nil {
		t.Fatalf("cancelling: %v", err)
	}
	job := h.waitFor(submitted.ID)

	if job.State != Cancelled {
		t.Fatalf("state = %s, want cancelled (error: %q)", job.State, job.Error)
	}
	if job.TimedOut {
		t.Error("a cancelled session was recorded as timed out")
	}
	if running.Process.PID > 0 && processGroupAlive(running.Process.PID) {
		t.Errorf("the session's process group %d is still alive after the cancel", running.Process.PID)
	}
	if failed := finished.failures(); len(failed) != 0 {
		t.Errorf("a cancel raised %d failure report(s)", len(failed))
	}
}

func TestASessionThatExitsNonzeroKeepsItsExitStatusAndIncidentPolicy(t *testing.T) {
	h, finished := sessionHarness(t, "test.session.exit", "client", undeclared("play_map", "exit", "3"))

	job := h.runToEnd(h.helperRequest("test.session.exit", "play_map"))

	if job.State != Failed {
		t.Fatalf("state = %s, want failed (error: %q)", job.State, job.Error)
	}
	if job.TimedOut {
		t.Error("a nonzero exit was recorded as a timeout")
	}
	if job.ExitCode == nil || *job.ExitCode != 3 {
		t.Errorf("exit code = %v, want 3", job.ExitCode)
	}
	if !strings.Contains(job.Error, "exited with status 3") {
		t.Errorf("error = %q, want the exit status named", job.Error)
	}
	if log := h.mustLog(job.ID, "stdout"); !strings.Contains(log, "about to exit 3") {
		t.Errorf("stdout = %q, want the program's own words kept", log)
	}
	if got := len(finished.failures()); got != 1 {
		t.Errorf("%d failure report(s), want the one exit failure", got)
	}
}
