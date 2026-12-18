package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/aub"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakintent"
)

// NEW_1255 (AUCOM #48): a Companion that restarts does not tell the editor a
// request it was reviewing has gone back to `received`.
//
// The sender's memory is gone after a restart, so the first watch rebuilt it
// from the intent store and said `received` for every held request with a
// fresh, higher sequence, which AUB keeps. Whether a person opened the review
// is a fact of the request, so it is kept with the request on disk and the
// first watch says it again. These tests restart the real server's sender
// against the fixture backend, over the real intent file.

// restartLeakSender is a Companion restart as far as the relay is concerned: the
// sender's table is memory, so a new one knows nothing; the intent file stays.
func restartLeakSender(m *machine) {
	m.server.leaks.close()
	m.server.leaks = newLeakSender(nil, m.server.leakSession, m.t.Logf)
}

func (m *machine) leakLinkFor(letter string) aub.LeakTestLink {
	return aub.LeakTestLink{AssetID: m.backend.asset.assetID, Revision: m.backend.asset.revision,
		ContentSHA256: m.backend.asset.digest(), RequestID: strings.Repeat(letter, 32)}
}

// lastLeakStatus is the newest status AUB was sent for a request ("" when none).
func (m *machine) lastLeakStatus(requestID string) string {
	m.backend.mu.Lock()
	defer m.backend.mu.Unlock()
	last := ""
	for _, line := range m.backend.leakStatuses {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == requestID {
			last = fields[1]
		}
	}
	return last
}

func (m *machine) watchLeakRequests() {
	m.t.Helper()
	if status, body := m.call(http.MethodGet, "/api/v1/leak-test/request", nil); status != http.StatusOK {
		m.t.Fatalf("the watch: %d %v", status, body)
	}
}

func (m *machine) reviewLeakRequest(requestID string) {
	m.t.Helper()
	if status, body := m.call(http.MethodPost, "/api/v1/leak-test/reviewing",
		map[string]any{"request_id": requestID}); status != http.StatusOK {
		m.t.Fatalf("reviewing: %d %v", status, body)
	}
}

// settleLeakStatuses waits until AUB has been sent `want` lines, then a moment
// longer so a line that should NOT be there has the time to arrive.
func (m *machine) settleLeakStatuses(want int) {
	m.t.Helper()
	if got := m.leakStatusesSoon(m.t, want); len(got) < want {
		m.t.Fatalf("AUB was sent %d status line(s), want %d: %v", len(got), want, got)
	}
	time.Sleep(300 * time.Millisecond)
}

func TestARestartKeepsAReviewedLeakRequestReviewing(t *testing.T) {
	m := newMachine(t)
	m.backend.savedAPMap("quake1")
	m.signIn()
	dir, err := m.server.configDir()
	if err != nil {
		t.Fatal(err)
	}
	path := leakintent.Path(dir)
	reviewed, waiting := m.leakLinkFor("a"), m.leakLinkFor("b")
	for _, link := range []aub.LeakTestLink{reviewed, waiting} {
		if err := leakintent.Receive(path, link, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	m.watchLeakRequests()
	m.settleLeakStatuses(2)

	// A person opens the review of one of them.
	m.reviewLeakRequest(reviewed.RequestID)
	m.settleLeakStatuses(3)
	if got := m.lastLeakStatus(reviewed.RequestID); got != leakReviewing {
		t.Fatalf("before the restart AUB holds %q for the reviewed request, want reviewing", got)
	}

	// The Companion restarts, and a request that arrived meanwhile is held too.
	restartLeakSender(m)
	fresh := m.leakLinkFor("c")
	if err := leakintent.Receive(path, fresh, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	m.watchLeakRequests()
	m.settleLeakStatuses(6)

	// The request AUB held as reviewing is not moved back a step.
	if got := m.lastLeakStatus(reviewed.RequestID); got != leakReviewing {
		t.Fatalf("after the restart AUB holds %q for the reviewed request, want reviewing", got)
	}
	// Requests nobody opened, and the one that just arrived, are still received.
	for _, link := range []aub.LeakTestLink{waiting, fresh} {
		if got := m.lastLeakStatus(link.RequestID); got != leakReceived {
			t.Fatalf("after the restart AUB holds %q for %s, want received", got, link.RequestID[:1])
		}
	}

	// A second restart changes nothing, and the watch repeating adds no line.
	restartLeakSender(m)
	m.watchLeakRequests()
	m.watchLeakRequests()
	m.settleLeakStatuses(9)
	if got := m.lastLeakStatus(reviewed.RequestID); got != leakReviewing {
		t.Fatalf("after a second restart AUB holds %q for the reviewed request, want reviewing", got)
	}
	if lines := m.leakStatusesSoon(t, 0); len(lines) != 9 {
		t.Fatalf("AUB was sent %d lines, want 9: %v", len(lines), lines)
	}
}

// The same link delivered again while it is under review (the operating system
// held it back, a second click) renews its lifetime and keeps the review.
func TestAReviewedLeakRequestDeliveredAgainStaysReviewed(t *testing.T) {
	m := newMachine(t)
	m.backend.savedAPMap("quake1")
	m.signIn()
	dir, err := m.server.configDir()
	if err != nil {
		t.Fatal(err)
	}
	path := leakintent.Path(dir)
	link := m.leakLinkFor("a")
	if err := leakintent.Receive(path, link, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	m.watchLeakRequests()
	m.reviewLeakRequest(link.RequestID)
	m.settleLeakStatuses(2)
	if err := leakintent.Receive(path, link, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	restartLeakSender(m)
	m.watchLeakRequests()
	m.settleLeakStatuses(3)
	if got := m.lastLeakStatus(link.RequestID); got != leakReviewing {
		t.Fatalf("AUB holds %q after a redelivery and a restart, want reviewing", got)
	}
}

// A request that was consumed (dismissed, or built) leaves nothing to say after
// a restart: the watch has no line for it, reviewed or not.
func TestADismissedReviewedLeakRequestIsNotSaidAgainAfterARestart(t *testing.T) {
	m := newMachine(t)
	m.backend.savedAPMap("quake1")
	m.signIn()
	dir, err := m.server.configDir()
	if err != nil {
		t.Fatal(err)
	}
	path := leakintent.Path(dir)
	link := m.leakLinkFor("a")
	if err := leakintent.Receive(path, link, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	m.watchLeakRequests()
	m.reviewLeakRequest(link.RequestID)
	m.settleLeakStatuses(2)
	if _, err := leakintent.Consume(path, link.RequestID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	restartLeakSender(m)
	m.watchLeakRequests()
	m.settleLeakStatuses(2)
	if lines := m.leakStatusesSoon(t, 0); len(lines) != 2 {
		t.Fatalf("a consumed request was said again after a restart: %v", lines)
	}
}
