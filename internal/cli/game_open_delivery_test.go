package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/joinintent"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakintent"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/web"
)

// AUCOM #27 (NEW_1341): `companion game open <link>` handed to a Companion that
// has a page open is DELIVERED to it and starts no browser. Before, it always
// asked the operating system to open the page again, and run under the
// Companion's own HOME that was a first-run window on a fresh profile, beside
// the notice the running Companion already shows.
//
// These run the real `serve` in this process, hold a page's lease over a real
// WebSocket, and run the real `game open` against it. The browser is a spy:
// every call to the opener is one browser the link would have started.

// browserSpy counts, and remembers, every page `game open` asked the OS to open.
type browserSpy struct {
	mu    sync.Mutex
	pages []string
}

func (b *browserSpy) open(page string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pages = append(b.pages, page)

	return nil
}

func (b *browserSpy) opened() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]string(nil), b.pages...)
}

// gameOpenAgainst runs `companion game open <args>` as the OS handler would: a
// fresh Env for the same configuration the served Companion uses.
func gameOpenAgainst(t *testing.T, served *servedCompanion, spy *browserSpy, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	out, errs := &syncBuffer{}, &syncBuffer{}
	env := &Env{Stdout: out, Stderr: errs, Version: "1.501", ConfigPath: served.env.ConfigPath,
		Lookenv: func(string) (string, bool) { return "", false }, URIRegistrar: isolatedRegistrar(t),
		OpenBrowser: spy.open}
	code = Run(env, append([]string{"game", "open"}, args...))

	return code, out.String(), errs.String()
}

func newTestToken(t *testing.T) *web.Token {
	t.Helper()
	token, err := web.NewToken()
	if err != nil {
		t.Fatal(err)
	}

	return token
}

func leakLink(request string) string {
	return "autopigeon://leaktest/map/abc123?revision=4&sha256=" + strings.Repeat("a", 64) + "&request=" + request
}

func pendingLeakRequests(t *testing.T, served *servedCompanion) []string {
	t.Helper()
	list, err := leakintent.List(leakintent.Path(filepath.Dir(served.env.ConfigPath)), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, item := range list {
		ids = append(ids, item.Request.RequestID)
	}

	return ids
}

func TestAGameLinkHandedToACompanionWithAPageStartsNoBrowser(t *testing.T) {
	served := startServe(t, []string{"serve", "--interactive", "--open"}, nil)
	page := served.lease()
	defer page.Close()
	spy := &browserSpy{}
	request := strings.Repeat("c", 32)

	code, stdout, stderr := gameOpenAgainst(t, served, spy, leakLink(request))
	if code != 0 {
		t.Fatalf("exit %d; stderr %q", code, stderr)
	}
	if got := spy.opened(); len(got) != 0 {
		t.Errorf("a Companion with a page open was handed a link and %d browser(s) were started: %v", len(got), got)
	}
	want := "http://" + served.address + "/#build"
	for _, line := range []string{
		"the Companion is open at " + want,
		"delivered to the running Companion: its open page shows this leak test; no browser was started",
	} {
		if !strings.Contains(stdout, line) {
			t.Errorf("stdout lacks %q:\n%s", line, stdout)
		}
	}
	// Exactly one handling event: the running instance holds the request once,
	// and answers for it as the page's own read does.
	if ids := pendingLeakRequests(t, served); len(ids) != 1 || ids[0] != request {
		t.Errorf("the running Companion holds %v, want exactly [%s]", ids, request)
	}
	status, body := served.api(http.MethodGet, "/api/v1/leak-test/pending?request_id="+request, "")
	if status != http.StatusOK || body["pending"] != true || body["request_id"] != request {
		t.Errorf("the page's read of the delivered link = %d %v", status, body)
	}

	// The same link delivered twice by the operating system: delivered again,
	// still no browser, still one request to handle.
	code, stdout, stderr = gameOpenAgainst(t, served, spy, leakLink(request))
	if code != 0 || !strings.Contains(stdout, "delivered to the running Companion") {
		t.Fatalf("the repeated delivery: exit %d; stdout %q stderr %q", code, stdout, stderr)
	}
	if got := spy.opened(); len(got) != 0 {
		t.Errorf("the repeated delivery started a browser: %v", got)
	}
	if ids := pendingLeakRequests(t, served); len(ids) != 1 {
		t.Errorf("a repeated delivery left %v pending, want one", ids)
	}
}

func TestAJoinLinkAndABuildRequestAreDeliveredTheSameWay(t *testing.T) {
	served := startServe(t, []string{"serve", "--interactive", "--open"}, nil)
	page := served.lease()
	defer page.Close()
	spy := &browserSpy{}
	dir := filepath.Dir(served.env.ConfigPath)

	if _, body := served.api(http.MethodGet, "/api/v1/games/pending/received", ""); body["received_at"] != "" {
		t.Fatalf("a Companion that was handed nothing says a link was received: %v", body)
	}
	code, stdout, stderr := gameOpenAgainst(t, served, spy, "autopigeon://join/ticket-one")
	if code != 0 || !strings.Contains(stdout, "delivered to the running Companion: its open page shows this game") {
		t.Fatalf("join link: exit %d; stdout %q stderr %q", code, stdout, stderr)
	}
	// The running page learns of it without a browser being asked: the stamp a
	// page already open watches for moves, and asking for it spends nothing.
	status, body := served.api(http.MethodGet, "/api/v1/games/pending/received", "")
	first, _ := body["received_at"].(string)
	if status != http.StatusOK || first == "" {
		t.Fatalf("the delivered join link left no stamp for the open page: %d %v", status, body)
	}
	_, again := served.api(http.MethodGet, "/api/v1/games/pending/received", "")
	if again["received_at"] != first {
		t.Errorf("reading the stamp changed it: %v then %v", first, again["received_at"])
	}
	if joinintent.Peek(joinintent.Path(dir), time.Now().UTC()).IsZero() {
		t.Error("the link was spent by looking at the stamp")
	}

	code, stdout, stderr = gameOpenAgainst(t, served, spy, "autopigeon://build/request/"+strings.Repeat("d", 32)+"?intent=build")
	if code != 0 || !strings.Contains(stdout, "delivered to the running Companion: its open page shows this build request") {
		t.Fatalf("build request: exit %d; stdout %q stderr %q", code, stdout, stderr)
	}
	if got := spy.opened(); len(got) != 0 {
		t.Errorf("a join link or a build request started a browser: %v", got)
	}
}

// With no page there is nothing for the link to be delivered to: the supported
// route is the user's own default browser, opened by the program the user's
// operating system ran, with that user's context.
func TestACompanionWithNoPageOpensTheLinkInTheDefaultBrowser(t *testing.T) {
	served := startServe(t, []string{"serve", "--stay-running", "--open"}, nil)
	spy := &browserSpy{}

	code, stdout, stderr := gameOpenAgainst(t, served, spy, leakLink(strings.Repeat("e", 32)))
	if code != 0 {
		t.Fatalf("exit %d; stderr %q", code, stderr)
	}
	want := "http://" + served.address + "/#build"
	if got := spy.opened(); len(got) != 1 || got[0] != want {
		t.Errorf("browsers started = %v, want exactly [%s]", got, want)
	}
	if strings.Contains(stdout, "delivered to the running Companion") || !strings.Contains(stdout, "has no page open") {
		t.Errorf("a link with nobody to show it was reported as delivered:\n%s", stdout)
	}

	// The page that was opened takes the lease; the next link is delivered to it.
	page := served.lease()
	defer page.Close()
	code, stdout, _ = gameOpenAgainst(t, served, spy, leakLink(strings.Repeat("f", 32)))
	if code != 0 || !strings.Contains(stdout, "delivered to the running Companion") {
		t.Errorf("after the page opened, the next link: exit %d; %q", code, stdout)
	}
	if got := spy.opened(); len(got) != 1 {
		t.Errorf("a second browser was started for a page that was already open: %v", got)
	}
}

// A link the Companion refuses is refused before anything is delivered, started
// or opened — whether or not a page is open.
func TestARefusedLinkIsDeliveredToNobodyAndStartsNoBrowser(t *testing.T) {
	served := startServe(t, []string{"serve", "--interactive", "--open"}, nil)
	page := served.lease()
	defer page.Close()
	spy := &browserSpy{}

	for _, link := range []string{
		leakLink(strings.Repeat("a", 32)) + "&then=https://example.test",
		"https://example.test/join/x",
		"autopigeon://build/request/short?intent=build",
	} {
		code, stdout, stderr := gameOpenAgainst(t, served, spy, link)
		if code == 0 {
			t.Errorf("%q was accepted (stdout %q)", link, stdout)
		}
		if strings.Contains(stdout, "delivered") || stderr == "" {
			t.Errorf("%q: stdout %q stderr %q", link, stdout, stderr)
		}
	}
	if got := spy.opened(); len(got) != 0 {
		t.Errorf("a refused link started a browser: %v", got)
	}
	if ids := pendingLeakRequests(t, served); len(ids) != 0 {
		t.Errorf("a refused link was recorded: %v", ids)
	}
}

// A link the person cancelled in the page is gone from the running instance, and
// the page that cancelled it is not sent anywhere by it again.
func TestACancelledLinkIsGoneFromTheRunningCompanionAndStartsNoBrowser(t *testing.T) {
	served := startServe(t, []string{"serve", "--interactive", "--open"}, nil)
	page := served.lease()
	defer page.Close()
	spy := &browserSpy{}
	request := strings.Repeat("9", 32)

	if code, _, stderr := gameOpenAgainst(t, served, spy, leakLink(request)); code != 0 {
		t.Fatalf("delivery: %s", stderr)
	}
	if status, body := served.api(http.MethodPost, "/api/v1/leak-test/dismiss", `{"request_id":"`+request+`"}`); status != http.StatusOK {
		t.Fatalf("cancelling it in the page: %d %v", status, body)
	}
	if ids := pendingLeakRequests(t, served); len(ids) != 0 {
		t.Fatalf("a cancelled request is still pending: %v", ids)
	}
	// A cancelled join link leaves nothing for the open page to move to.
	if code, _, _ := gameOpenAgainst(t, served, spy, "autopigeon://join/ticket-cancelled"); code != 0 {
		t.Fatal("join delivery failed")
	}
	if status, _ := served.api(http.MethodPost, "/api/v1/games/pending/dismiss", `{}`); status != http.StatusOK {
		t.Fatalf("cancelling the join link: %d", status)
	}
	if _, body := served.api(http.MethodGet, "/api/v1/games/pending/received", ""); body["received_at"] != "" {
		t.Errorf("a cancelled join link still moves the page: %v", body)
	}
	if got := spy.opened(); len(got) != 0 {
		t.Errorf("cancelling started a browser: %v", got)
	}
}

// No Companion running for this configuration — or a stale token and address
// left by one that was killed — is not an instance that accepted the link: the
// link is recorded and the Companion started with the user's own context, as
// before. --no-browser opens and starts nothing.
func TestALinkWithNoRunningCompanionIsRecordedAndStartsNothingWhenAskedNotTo(t *testing.T) {
	env, stdout, stderr := testEnv(t)
	dir := filepath.Dir(env.ConfigPath)
	// What a killed Companion leaves behind: a token and an address nobody answers.
	if err := web.WriteToken(web.TokenPath(dir), newTestToken(t)); err != nil {
		t.Fatal(err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	address := dead.URL
	dead.Close()
	if err := web.WriteURL(web.URLPath(dir), address); err != nil {
		t.Fatal(err)
	}
	spy := &browserSpy{}
	env.OpenBrowser = spy.open

	if code := Run(env, []string{"game", "open", "--no-browser", leakLink(strings.Repeat("b", 32))}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "the link is recorded; start the Companion") || strings.Contains(stdout.String(), "delivered") {
		t.Errorf("a stale instance accepted the link: %q", stdout.String())
	}
	if got := spy.opened(); len(got) != 0 {
		t.Errorf("browsers started: %v", got)
	}
	if list, _ := leakintent.List(leakintent.Path(dir), time.Now().UTC()); len(list) != 1 {
		t.Errorf("the link was not recorded for the next Companion: %v", list)
	}
}

// What cannot be asked is not "a page is open". A Companion that does not answer
// the question (an older build, a wrong answer) gets the browser, as before.
func TestAnInstanceThatCannotSayWhetherAPageIsOpenIsNotAssumedToHaveOne(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"no such route": func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) },
		"no count":      func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"mode":"server"}`)) },
		"not JSON":      func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`<html>`)) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			server := httptest.NewServer(handler)
			defer server.Close()
			if err := web.WriteToken(web.TokenPath(dir), newTestToken(t)); err != nil {
				t.Fatal(err)
			}
			if err := web.WriteURL(web.URLPath(dir), server.URL); err != nil {
				t.Fatal(err)
			}
			if pages, known := attachedPages(dir); known || pages != 0 {
				t.Errorf("attachedPages = %d, %v; want unknown", pages, known)
			}
		})
	}
}
