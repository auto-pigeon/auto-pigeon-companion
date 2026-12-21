//go:build linux

package job

import (
	"sync"
	"testing"
	"time"
)

// AUCOM #30 (NEW_1340): a job read Running a moment before its sampler was
// registered, so a Live read in that window answered with no Resources.
// Running is published only after the sampler is registered.
//
// These tests hold the registration still with a barrier at the service's one
// seam, [Service.beforeSamplerRegistered], and look at what a reader sees. They
// are not tied to Linux: a platform that cannot read a process tree registers a
// sampler that says it is unavailable, and that is a reading too.

// registrationBarrier holds every job at the moment its sampler exists and has
// not yet been registered.
type registrationBarrier struct {
	mu      sync.Mutex
	reached []string
	arrived chan string
	release chan struct{}
	once    sync.Once
}

// open lets every held job through. It is safe to call twice, and a cleanup
// calls it too: a test that fails while holding a job must not leave the
// service's Close waiting for a worker nobody will release.
func (b *registrationBarrier) open() { b.once.Do(func() { close(b.release) }) }

func newRegistrationBarrier(t *testing.T, h *harness) *registrationBarrier {
	b := &registrationBarrier{arrived: make(chan string, 8), release: make(chan struct{})}
	h.service.beforeSamplerRegistered = func(id string) {
		b.mu.Lock()
		b.reached = append(b.reached, id)
		b.mu.Unlock()
		b.arrived <- id
		<-b.release
	}
	t.Cleanup(b.open)
	return b
}

func (b *registrationBarrier) wait(t *testing.T) string {
	t.Helper()
	select {
	case id := <-b.arrived:
		return id
	case <-time.After(30 * time.Second):
		t.Fatal("no job reached the sampler registration barrier")
		return ""
	}
}

func (b *registrationBarrier) count(id string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, got := range b.reached {
		if got == id {
			n++
		}
	}
	return n
}

func (h *harness) registered(id string) bool {
	h.service.mu.Lock()
	defer h.service.mu.Unlock()
	_, ok := h.service.samplers[id]
	return ok
}

func TestRunningIsNotPublishedUntilTheSamplerIsRegistered(t *testing.T) {
	h := newHarness(t, fixtureProfile(t, "test.sampler.order", modeAction("hold", "sleep", "30")))
	barrier := newRegistrationBarrier(t, h)

	job, err := h.service.Submit(h.helperRequest("test.sampler.order", "hold"))
	if err != nil {
		t.Fatal(err)
	}
	if got := barrier.wait(t); got != job.ID {
		t.Fatalf("barrier reached by %s, want %s", got, job.ID)
	}

	// The process exists and the sampler is built, but neither Running nor the
	// registration has happened: the old order published Running here.
	for i := 0; i < 20; i++ {
		got, err := h.service.Get(job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == Running {
			t.Fatalf("job is Running before its sampler is registered")
		}
		if h.registered(job.ID) {
			t.Fatalf("a sampler is registered while the barrier holds it")
		}
		time.Sleep(10 * time.Millisecond)
	}

	barrier.open()
	running := waitForState(t, h, job.ID, Running)
	if view := h.service.Live(running); view.Resources == nil {
		t.Fatalf("a job read as Running has no resource reading")
	}
	h.service.mu.Lock()
	registrations := len(h.service.samplers)
	h.service.mu.Unlock()
	if registrations != 1 {
		t.Errorf("%d samplers registered for one job, want 1", registrations)
	}
	if n := barrier.count(job.ID); n != 1 {
		t.Errorf("the registration ran %d times for one job, want 1", n)
	}

	// A truly Running job's sampler answers through the same state surface a
	// person's page reads.
	if view := liveOf(t, h, job.ID); view.Resources == nil || view.Resources.State == "" {
		t.Errorf("a running job's reading = %+v", view.Resources)
	}

	if _, err := h.service.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	ended := h.waitFor(job.ID)
	if ended.State != Cancelled || ended.Resources == nil {
		t.Errorf("ended %s with summary %+v, want cancelled with one", ended.State, ended.Resources)
	}
	if left := samplersLeft(h); left != 0 {
		t.Errorf("%d samplers left after the job ended", left)
	}
}

func TestAShortLivedJobRegistersItsSamplerOnceAndLeavesNoneBehind(t *testing.T) {
	h := newHarness(t, fixtureProfile(t, "test.sampler.quick", modeAction("quick", "exit", "0")))
	barrier := newRegistrationBarrier(t, h)

	job, err := h.service.Submit(h.helperRequest("test.sampler.quick", "quick"))
	if err != nil {
		t.Fatal(err)
	}
	barrier.wait(t)
	// The program has most likely exited by now; the registration still comes
	// before Running, and the job still ends by the normal road.
	if got, _ := h.service.Get(job.ID); got.State == Running {
		t.Fatalf("job is Running before its sampler is registered")
	}
	barrier.open()

	ended := h.waitFor(job.ID)
	if ended.State != Succeeded {
		t.Fatalf("state = %s, want succeeded (error: %s)", ended.State, ended.Error)
	}
	if ended.Resources == nil {
		t.Errorf("a short job's record has no resource summary")
	}
	if n := barrier.count(job.ID); n != 1 {
		t.Errorf("the registration ran %d times, want 1", n)
	}
	if left := samplersLeft(h); left != 0 {
		t.Errorf("%d samplers left after a short job", left)
	}
}

func TestAJobCancelledWhileItsSamplerIsBeingRegisteredEndsCancelledAndCleansUp(t *testing.T) {
	h := newHarness(t, fixtureProfile(t, "test.sampler.cancel", modeAction("hold", "sleep", "30")))
	barrier := newRegistrationBarrier(t, h)

	first, err := h.service.Submit(h.helperRequest("test.sampler.cancel", "hold"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.service.Submit(h.helperRequest("test.sampler.cancel", "hold"))
	if err != nil {
		t.Fatal(err)
	}
	// Both workers are now held at the barrier, so the third job waits in the
	// queue: it is cancelled before it is ready, and no process or sampler may
	// ever exist for it.
	barrier.wait(t)
	barrier.wait(t)
	queued, err := h.service.Submit(h.helperRequest("test.sampler.cancel", "hold"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Cancel(queued.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Cancel(first.ID); err != nil {
		t.Fatal(err)
	}

	barrier.open()
	for _, id := range []string{first.ID, queued.ID} {
		if ended := h.waitFor(id); ended.State != Cancelled {
			t.Errorf("job %s ended %s, want cancelled", id, ended.State)
		}
	}
	if n := barrier.count(queued.ID); n != 0 {
		t.Errorf("a job cancelled in the queue reached the registration %d times, want 0", n)
	}
	if n := barrier.count(first.ID); n != 1 {
		t.Errorf("the cancelled job registered %d times, want 1", n)
	}
	if _, err := h.service.Cancel(second.ID); err != nil {
		t.Fatal(err)
	}
	if ended := h.waitFor(second.ID); ended.State != Cancelled {
		t.Errorf("job %s ended %s, want cancelled", second.ID, ended.State)
	}
	if left := samplersLeft(h); left != 0 {
		t.Errorf("%d samplers left after every job ended", left)
	}
}

// Whenever a reader sees Running, the resource reading is already there: the
// loop reads the state first and the live view second, as a page does, over
// jobs short enough that a window of any size would be hit.
func TestEveryReaderOfARunningJobFindsItsResourceReading(t *testing.T) {
	h := newHarness(t, fixtureProfile(t, "test.sampler.reader", modeAction("brief", "sleep", "1")))
	for i := 0; i < 4; i++ {
		job, err := h.service.Submit(h.helperRequest("test.sampler.reader", "brief"))
		if err != nil {
			t.Fatal(err)
		}
		seen := false
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
			got, err := h.service.Get(job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.State == Running {
				seen = true
				if view := h.service.Live(got); view.Resources == nil {
					// The record read above is a moment old: a job that ended
					// since has dropped its sampler and the stale copy holds no
					// summary yet. Only a job still Running owes a reading.
					if again, err := h.service.Get(job.ID); err != nil {
						t.Fatal(err)
					} else if again.State == Running {
						t.Fatalf("job %s read Running, and its live view has no resources", job.ID)
					}
				}
			}
			if got.State.Terminal() {
				break
			}
		}
		if !seen {
			t.Logf("job %s ended before a reader saw it Running", job.ID)
		}
		h.waitFor(job.ID)
	}
	if left := samplersLeft(h); left != 0 {
		t.Errorf("%d samplers left", left)
	}
}
