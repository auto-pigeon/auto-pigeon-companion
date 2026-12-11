package web

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/testhome"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/aub"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/config"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/converter"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/enginefixture"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/job"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/pathpick"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/q2fixture"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/texturebundle"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/tooluse"
)

// A whole fixture machine: a backend with one map on it, a toolchain, an
// engine, and the real server wired to all three.
//
// It is here rather than in a shared package for the reason the other per-
// package fixtures in this repository are: one package needs it. What it must
// not be is a second implementation of anything real — the executor, the build
// runner, the catalog, the asset cache and the HTTP surface are all the shipped
// ones. The only fakes are the backend on the far side of the network and the
// two programs, and both of those are fakes because the real ones are a
// commercial game and a compiler nobody's CI has.

// buildHelperFlag makes this test binary behave as the fixture compiler.
//
// An argument rather than an environment variable, because the executor
// deliberately does not pass its own environment to a job — a fixture that
// depended on one would be testing around the thing it is meant to exercise.
const buildHelperFlag = "-aucom-web-build-helper"

// holdUntilKey is the worldspawn key whose value, a file path, holds the
// fixture compiler until that file exists; see holdIfAsked. A key and not a
// comment: a map from Auto-Pigeon is compiled as a canonical copy that keeps
// every key and no comment (internal/build/mapconfine.go, NEW_434).
const holdUntilKey = "_aucom_test_hold_until"

// heldWorld is a worldspawn-only map that holds the fixture compiler until gate
// exists.
func heldWorld(gate string) string {
	return "{\n\"classname\" \"worldspawn\"\n\"" + holdUntilKey + "\" \"" + gate + "\"\n}\n"
}

// fixtureValues is every value of key in a map's text, from the
// `"key" "value"` lines both a hand-written map and a canonical copy carry.
func fixtureValues(contents []byte, key string) []string {
	var values []string
	for _, line := range strings.Split(string(contents), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "\""+key+"\" \""); ok {
			values = append(values, strings.TrimSuffix(rest, "\""))
		}
	}
	return values
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case buildHelperFlag:
			os.Exit(buildHelperMain(os.Args[2:]))
		case enginefixture.Flag:
			os.Exit(enginefixture.Main(os.Args[2:]))
		case leakQbspFlag:
			os.Exit(leakQbspMain(os.Args[2:]))
		case leaseHelperFlag:
			os.Exit(leaseHelperMain(os.Args[2:]))
		}
	}
	// A build takes a lease in the tools folder (01_NEW_368): never the
	// person's own one, whatever a test's configuration says.
	tools, err := os.MkdirTemp("", "aucom-web-tools-")
	if err != nil {
		panic(err)
	}
	os.Setenv(config.EnvToolsDir, tools)
	// And a home of its own (NEW_508A, issue #5): these tests left lock guards
	// in the real configuration directory, play-runs and assets in the real
	// cache, a browser's downloads in ~/Downloads and a mimeapps.list in the
	// real data directory. testhome.Run fails the run if the real profile
	// changed anyway.
	code := testhome.Run(m.Run)
	os.RemoveAll(tools)
	os.Exit(code)
}

// buildHelperMain is the fixture compiler: it reads a `.map` and writes a
// `.bsp` beside where it was told to, the way a real one does.
func buildHelperMain(args []string) int {
	failing := false
	if len(args) > 0 && args[0] == "--fail" {
		failing, args = true, args[1:]
	}
	// `-wadpath <directory>`: the flag and the directory as two argv elements,
	// which is how the real `qbsp` takes it. The fixture LISTS the directory,
	// so a test can prove the compiler was handed the verified bundle rather
	// than merely that an argument appeared in a preview.
	wadpath := ""
	if len(args) >= 2 && args[0] == "-wadpath" {
		wadpath, args = args[1], args[2:]
	}
	if wadpath != "" {
		names, err := os.ReadDir(wadpath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "helper: -wadpath", err)

			return 1
		}
		for _, name := range names {
			fmt.Println("wadpath holds", name.Name())
		}
	}
	// NEW_265: a person's own flags arrive here, before the operands. The
	// fixture takes three of its own — `--slow=<ms>` between lines,
	// `--sidecar` to write its transcript to `<destination stem>.log` and
	// nothing to stdout (EricW on Windows), `--lines=<n>` — and echoes every
	// flag it was given, so a test sees the exact argv the program received.
	slow, sidecar, lines, quake2 := 0, false, 0, false
	var flags []string
	for len(args) > 2 && strings.HasPrefix(args[0], "-") {
		flag := args[0]
		flags, args = append(flags, flag), args[1:]
		switch {
		case strings.HasPrefix(flag, "--slow="):
			fmt.Sscanf(strings.TrimPrefix(flag, "--slow="), "%d", &slow)
		case strings.HasPrefix(flag, "--lines="):
			fmt.Sscanf(strings.TrimPrefix(flag, "--lines="), "%d", &lines)
		case flag == "--sidecar":
			sidecar = true
		case flag == "--q2bsp":
			// Q2_020: write a Quake II BSP — IBSP 38 naming one texture — so
			// a build of a Quake II fixture pipeline can be packaged.
			quake2 = true
		}
	}
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "helper: compile takes a source and a destination")
		return 2
	}
	source, destination := args[0], args[1]
	if len(flags) > 0 {
		out := os.Stdout
		if sidecar {
			log, err := os.Create(strings.TrimSuffix(destination, filepath.Ext(destination)) + ".log")
			if err != nil {
				fmt.Fprintln(os.Stderr, "helper:", err)
				return 1
			}
			defer log.Close()
			out = log
		}
		for _, flag := range flags {
			fmt.Fprintf(out, "argv flag %s\n", flag)
		}
		for i := 1; i <= lines; i++ {
			fmt.Fprintf(out, "compile line %d\n", i)
			_ = out.Sync()
			time.Sleep(time.Duration(slow) * time.Millisecond)
		}
		if failing {
			fmt.Fprintln(out, "*** ERROR: FATAL the map leaks")
			_ = out.Sync()
		}
	}
	holdIfAsked(source)
	if failing {
		// The shape a real compiler's failure has: a message a person can read,
		// on stderr, and a non-zero status.
		fmt.Fprintln(os.Stderr, "*** ERROR: could not open the texture wad")
		return 3
	}
	contents, err := os.ReadFile(source)
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		return 1
	}
	fmt.Println("reading", filepath.Base(source))
	output := append([]byte("BSP:"), contents...)
	if quake2 {
		// The source names any further texture in a `_aucom_test_q2texture`
		// key, so a test can compile a map that uses an account texture.
		textures := append([]string{q2FixtureTexture}, fixtureValues(contents, "_aucom_test_q2texture")...)
		output = q2fixture.BSP(`{ "classname" "worldspawn" }`, textures...)
	}
	if err := os.WriteFile(destination, output, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		return 1
	}
	fmt.Println("wrote", filepath.Base(destination))
	return 0
}

// holdIfAsked keeps the fixture compiler running while its source says to.
//
// A source that says `// hold-until <path>` holds until that file exists: a
// test decides when this build finishes, rather than guessing how long one
// takes (NEW_323B). In the source because the source is the one thing a test
// hands the compiler without changing the tool profile every other test's
// digests are computed over. A source that cannot be read holds nothing; the
// compile reports that itself.
func holdIfAsked(source string) {
	contents, err := os.ReadFile(source)
	if err != nil {
		return
	}
	for _, gate := range fixtureValues(contents, holdUntilKey) {
		fmt.Println("holding")
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(strings.TrimSpace(gate)); err == nil {
				break
			}
		}
	}
}

// --- the fake backend -------------------------------------------------------

// fixtureMap is the one asset the fixture backend serves.
type fixtureAsset struct {
	assetType  string
	assetID    string
	name       string
	revisionID string
	revision   int
	fileName   string
	body       []byte
}

func (a fixtureAsset) digest() string {
	sum := sha256.Sum256(a.body)
	return hex.EncodeToString(sum[:])
}

// manifestDigest is the server's digest over the ordered file list, which is
// what a revision record carries as its identity.
func (a fixtureAsset) manifestDigest() string {
	sum := sha256.Sum256([]byte(a.fileName + "\n" + a.digest() + "\n"))
	return hex.EncodeToString(sum[:])
}

type fixtureBackend struct {
	// handoffAcks is every handoff acknowledgement posted (NEW_368);
	// handoffAcksAbsent answers the route 404, as an AUB from before it.
	handoffAcks       []map[string]any
	handoffAckPosts   int
	handoffAcksAbsent bool

	// userID is the id the login answers with; empty is "user1".
	userID string
	// extra answers a request before the fixture's own routes, when it wants it.
	extra func(w http.ResponseWriter, r *http.Request) bool

	server *httptest.Server
	asset  fixtureAsset
	// assetMu guards asset; see assetNow.
	assetMu sync.RWMutex
	token   string
	email   string

	// served counts requests, so a test can assert that a restart read from
	// disk rather than going back to the network.
	mu     sync.Mutex
	served int
	// servedWith counts them by the session they carried.
	servedWith map[string]int

	// games, when set, answers the hosted-game, game-profile and profile
	// catalogue routes (244F). See games_test.go.
	games http.Handler

	// textures, when set, is the bundle the texture-export route serves
	// instead of the default two-WAD one.
	textures []byte
	// textureExports counts texture-export requests, so a test can tell a
	// cold fetch from a reuse; textureRefusal, when set, is the status the
	// route answers instead of a bundle (NEW_357).
	textureExports int
	textureRefusal int
	// textureRequirements replaces the requirements answer when set (NEW_505).
	textureRequirements map[string]any

	// notices, when set, answers AUB's operational-notice route (241).
	// Unset, the route is a 404, as on a deployment that predates it.
	notices http.Handler

	// gallery, when set, is the gallery origin AUB's public site-links route
	// names (NEW_247A2). Unset, the route is a 404: a deployment that has
	// not said where its gallery is.
	gallery string

	// Captures one private compiler result sent back through AUB.
	leakResult    map[string]any
	leakRequestID string
	// leakEditorReturn, when set, is the editor address the receipt for a
	// delivered result carries (AUCOM #37): no AUB sends one yet (NEW_633).
	leakEditorReturn func(requestID string) string
	// leakStatuses is every progress line relayed for the editor, in order,
	// as "<request id> <state> <stage>"; refuseLeakResult makes the result
	// rendezvous answer 503, the way an AUB that is away does.
	leakStatuses     []string
	refuseLeakResult bool
	// holdLeakResult, when set, stops the result rendezvous until it is
	// closed, and leakResultHeld is closed when the first one gets there: a
	// slow network, on demand (NEW_371D).
	holdLeakResult chan struct{}
	leakResultHeld chan struct{}
	// failLeakStatus answers that many progress POSTs with 503 before letting
	// one through; leakStatusPosts counts every one that arrived, refused or
	// not, and leakStatusBodies keeps the accepted documents.
	failLeakStatus   int
	leakStatusPosts  int
	leakStatusBodies []map[string]any
	// refusedTokens is every session AUB no longer accepts: each Companion
	// route answers 401 to one, the way a token past its lifetime is answered.
	// A set, and nothing leaves it. It was one token, replaced when a test
	// moved on to its next scenario — so a POST still in the air from the
	// scenario before arrived to find its own token forgotten and was ACCEPTED,
	// which is what failed the Windows release run (NEW_323B). A server does
	// not start accepting a session because a different one was refused later.
	refusedTokens map[string]bool
	// leakStatusTokens is the session each progress POST arrived with, in
	// order, refused or not; leakStatusArrival, when set, runs as one arrives
	// and before it is answered, so a test can hold a POST in the air.
	leakStatusTokens  []string
	leakStatusArrival func(token string)

	// holdDetail, when set, holds every map-detail request until it is
	// closed or the caller gives up: a slow AUB (NEW_265A).
	holdDetail chan struct{}

	// textureOutages answers that many texture-export requests 503 with no
	// reason, the way a server that is away does (NEW_363, NEW_360 F3).
	textureOutages int
	// catalogFault, when its status is set, is what the catalog route answers
	// instead of the list: a status and AUB's reason code (NEW_363, F2).
	catalogFault struct {
		status  int
		reason  string
		message string
	}
	// holdCatalog, when set, holds every catalog request until it is closed:
	// an answer that arrives after the person switched account (NEW_363).
	holdCatalog chan struct{}

	// buildRequests answers AUB's build-request routes, by request id: what a
	// GET returns. buildStatuses is every status AUB STORED, in order, as
	// "<id> <state> <stage>"; buildStatusPosts counts every POST, stored or
	// not. AUB's rules hold: a terminal state is final and a lower sequence
	// than the one stored is ignored — both answered `superseded`.
	buildRequests     map[string]map[string]any
	buildStatuses     []string
	buildStatusBodies []map[string]any
	buildStatusPosts  int
	// failBuildStatus answers that many status POSTs 503 first.
	failBuildStatus int
	// buildStatusStored is closed, and replaced, each time a status is
	// stored: what awaitBuildStatus waits on instead of a quiet period
	// (NEW_624, #47). Nil until somebody waits.
	buildStatusStored chan struct{}
}

// serveBuildRequest is AUB's build-request store, as the contract says it.
func (b *fixtureBackend) serveBuildRequest(w http.ResponseWriter, r *http.Request, rest string) {
	write := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	id, tail, _ := strings.Cut(rest, "/")
	b.mu.Lock()
	defer b.mu.Unlock()
	request := b.buildRequests[id]
	if request == nil {
		write(http.StatusNotFound, map[string]any{"code": 404, "message": "The requested resource wasn't found."})
		return
	}
	switch {
	case r.Method == http.MethodGet && tail == "":
		write(http.StatusOK, request)
	case r.Method == http.MethodPost && tail == "status":
		b.buildStatusPosts++
		if b.failBuildStatus > 0 {
			b.failBuildStatus--
			write(http.StatusServiceUnavailable, map[string]any{"message": "the server is away"})
			return
		}
		var status map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&status); err != nil ||
			status["schema_version"] != aub.BuildRequestStatusSchema {
			write(http.StatusBadRequest, map[string]any{"message": "bad status"})
			return
		}
		sequence, _ := status["sequence"].(float64)
		held, _ := request["sequence"].(float64)
		stored, _ := request["state"].(string)
		if aub.BuildRequestTerminal(stored) || sequence <= held {
			write(http.StatusOK, map[string]any{"request_id": id, "state": stored, "superseded": true})
			return
		}
		state, _ := status["state"].(string)
		stage, _ := status["stage"].(string)
		request["state"], request["sequence"] = state, sequence
		b.buildStatusBodies = append(b.buildStatusBodies, status)
		b.buildStatuses = append(b.buildStatuses, strings.TrimSpace(id+" "+state+" "+stage))
		if b.buildStatusStored != nil {
			close(b.buildStatusStored)
			b.buildStatusStored = nil
		}
		write(http.StatusOK, map[string]any{"request_id": id, "state": state, "superseded": false})
	default:
		write(http.StatusMethodNotAllowed, map[string]any{"message": "no"})
	}
}

func (b *fixtureBackend) catalogFaulted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.catalogFault.status != 0
}

func (b *fixtureBackend) waitOutLeakResultHold() {
	b.mu.Lock()
	hold, held := b.holdLeakResult, b.leakResultHeld
	b.leakResultHeld = nil
	b.mu.Unlock()
	if held != nil {
		close(held)
	}
	if hold != nil {
		<-hold
	}
}

func (b *fixtureBackend) refusesLeakResult() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.refuseLeakResult
}

// refuse makes AUB refuse a session from now on.
func (b *fixtureBackend) refuse(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refusedTokens == nil {
		b.refusedTokens = map[string]bool{}
	}
	b.refusedTokens[token] = true
}

// statusArrivals is the session of every progress POST that reached AUB since
// the first `from` of them, refused or not.
func (b *fixtureBackend) statusArrivals(from int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.leakStatusTokens[from:]...)
}

func (b *fixtureBackend) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.served
}

// countWith is how many requests carried this session.
func (b *fixtureBackend) countWith(token string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.servedWith[token]
}

func newFixtureBackend(t *testing.T) *fixtureBackend {
	t.Helper()
	backend := &fixtureBackend{
		token: "fixture-session-token",
		email: "mapper@example.test",
		asset: fixtureAsset{
			assetType:  "map",
			assetID:    "map-e1m1",
			name:       "First Coast",
			revisionID: "rev-000004",
			revision:   4,
			fileName:   "e1m1.map",
			body:       []byte("{ \"classname\" \"worldspawn\" }\n"),
		},
	}
	backend.server = httptest.NewServer(http.HandlerFunc(backend.serve))
	t.Cleanup(backend.server.Close)
	return backend
}

func (b *fixtureBackend) url() string { return b.server.URL }

func (b *fixtureBackend) userIDNow() string {
	if b.userID == "" {
		return "user1"
	}
	return b.userID
}

// savedAPMap makes the one asset a saved APMap that declares a game, which is
// what a map in an account is: the leak review reads the game out of exactly
// these bytes (`Q3_018`).
func (b *fixtureBackend) savedAPMap(game string) {
	b.asset.fileName = "fixture.apmap"
	b.asset.body = []byte(`{"apmap_version":"1.5","document_id":"fixture:full_map","revision":0,"game":"` + game + `","entities":[]}`)
}

func (b *fixtureBackend) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.served++
	if b.servedWith == nil {
		b.servedWith = map[string]int{}
	}
	b.servedWith[r.Header.Get("Authorization")]++
	b.mu.Unlock()
	write := func(body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	path := r.URL.Path
	// A test's own routes first (NEW_508A: the profile catalog).
	if b.extra != nil && b.extra(w, r) {
		return
	}

	// The login route, which is PocketBase's shape rather than the Companion
	// API's — the client authenticates before it knows anything else.
	if strings.HasSuffix(path, "/auth-with-password") {
		write(map[string]any{
			"token":  b.token,
			"record": map[string]any{"id": b.userIDNow(), "email": b.email},
		})
		return
	}

	// The map texture export (`AUCOM/AUE/AUT 246I1`). Outside the Companion
	// prefix, because AUB serves it under the map routes, and pinned to the
	// exact revision the caller asked for: a mismatch is the refusal the real
	// deployment makes, not a bundle for a different revision.
	if strings.HasPrefix(path, "/api/maps/") && strings.HasSuffix(path, "/texture-export") {
		b.serveTextureExport(w, r)
		return
	}

	// What My Maps shows on a map's card: the WADs it declares, never the
	// bundle itself.
	if strings.HasPrefix(path, "/api/maps/") && strings.HasSuffix(path, "/texture-requirements") {
		b.mu.Lock()
		answer := b.textureRequirements
		b.mu.Unlock()
		if answer != nil {
			write(answer)
			return
		}
		write(map[string]any{
			"map_id":        strings.TrimSuffix(strings.TrimPrefix(path, "/api/maps/"), "/texture-requirements"),
			"revision":      4,
			"wad_state":     "multiple",
			"wads_declared": []string{"first.wad", "second.wad"},
			"texture_count": 3,
		})
		return
	}

	if b.gallery != "" && path == aub.SiteLinksPath {
		write(map[string]any{"gallery_url": b.gallery})
		return
	}
	if b.notices != nil && path == aub.NoticesPath {
		b.notices.ServeHTTP(w, r)
		return
	}
	if b.games != nil && (strings.HasPrefix(path, aub.HostedGamePrefix) ||
		strings.HasPrefix(path, "/api/game-profiles") || strings.HasPrefix(path, aub.ProfileCatalogPrefix)) {
		b.games.ServeHTTP(w, r)
		return
	}
	if !strings.HasPrefix(path, aub.CompanionPrefix) {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(path, aub.CompanionPrefix+"/leak-status/") && r.Method == http.MethodPost {
		b.mu.Lock()
		b.leakStatusTokens = append(b.leakStatusTokens, r.Header.Get("Authorization"))
		arrival := b.leakStatusArrival
		b.mu.Unlock()
		if arrival != nil {
			arrival(r.Header.Get("Authorization"))
		}
	}
	b.mu.Lock()
	rejected := b.refusedTokens[r.Header.Get("Authorization")]
	b.mu.Unlock()
	if r.Header.Get("Authorization") == "" || rejected {
		w.WriteHeader(http.StatusUnauthorized)
		write(map[string]any{"code": "unauthorized", "message": "The request requires valid record authorization token."})
		return
	}
	rest := strings.TrimPrefix(path, aub.CompanionPrefix)
	asset := b.assetNow()

	switch {
	case strings.HasPrefix(rest, "/handoff-acks/") && r.Method == http.MethodPost:
		b.mu.Lock()
		b.handoffAckPosts++
		absent := b.handoffAcksAbsent
		b.mu.Unlock()
		if absent {
			http.NotFound(w, r)
			return
		}
		var ack map[string]any
		if err := json.NewDecoder(r.Body).Decode(&ack); err != nil || ack["schema_version"] != aub.HandoffAckSchema {
			http.Error(w, "bad ack", http.StatusBadRequest)
			return
		}
		ack["request_id"] = strings.TrimPrefix(rest, "/handoff-acks/")
		b.mu.Lock()
		b.handoffAcks = append(b.handoffAcks, ack)
		sequence := len(b.handoffAcks)
		b.mu.Unlock()
		write(map[string]any{"sequence": sequence})
		return
	case strings.HasPrefix(rest, "/build-requests/"):
		b.serveBuildRequest(w, r, strings.TrimPrefix(rest, "/build-requests/"))
		return
	case strings.HasPrefix(rest, "/leak-status/") && r.Method == http.MethodPost:
		var status map[string]any
		if err := json.NewDecoder(r.Body).Decode(&status); err != nil || status["schema_version"] != aub.LeakStatusSchema {
			http.Error(w, "bad status", http.StatusBadRequest)
			return
		}
		stage, _ := status["stage"].(string)
		if len(stage) > 24 {
			stage = stage[:24]
		}
		b.mu.Lock()
		b.leakStatusPosts++
		if b.failLeakStatus > 0 {
			b.failLeakStatus--
			b.mu.Unlock()
			http.Error(w, `{"message":"the server is away"}`, http.StatusServiceUnavailable)
			return
		}
		b.leakStatusBodies = append(b.leakStatusBodies, status)
		b.leakStatuses = append(b.leakStatuses, strings.TrimSpace(fmt.Sprintf("%s %v %s",
			strings.TrimPrefix(rest, "/leak-status/"), status["state"], stage)))
		b.mu.Unlock()
		write(map[string]any{"state": status["state"]})
		return
	case strings.HasPrefix(rest, "/leak-results/") && r.Method == http.MethodPost && b.refusesLeakResult():
		http.Error(w, `{"message":"the server is away"}`, http.StatusServiceUnavailable)
		return
	case strings.HasPrefix(rest, "/leak-results/") && r.Method == http.MethodPost:
		b.waitOutLeakResultHold()
		var result map[string]any
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
			http.Error(w, "bad result", http.StatusBadRequest)
			return
		}
		b.mu.Lock()
		b.leakResult = result
		b.leakRequestID = strings.TrimPrefix(rest, "/leak-results/")
		editor := b.leakEditorReturn
		b.mu.Unlock()
		// AUB's own receipt: `{"request_id", "received"}` (AUB leakresult.go).
		receipt := map[string]any{"request_id": strings.TrimPrefix(rest, "/leak-results/"), "received": true}
		if editor != nil {
			if address := editor(strings.TrimPrefix(rest, "/leak-results/")); address != "" {
				receipt["editor_return_url"] = address
			}
		}
		w.WriteHeader(http.StatusCreated)
		write(receipt)
		return
	case rest == "/capabilities":
		write(map[string]any{
			"api_version": aub.CompanionAPIVersion,
			"session": map[string]any{
				"auth_collection": "users", "token_lifetime_seconds": 3600,
				"login_path": "/api/collections/users/auth-with-password",
			},
			"download": map[string]any{"digest_algorithm": "sha256"},
			"asset_types": []map[string]any{
				{"asset_type": asset.assetType, "revision_addressing": "revision_id", "history": true},
			},
			"page":        map[string]any{"catalog_default_limit": 25, "catalog_max_limit": 100},
			"server_time": "2026-09-07T00:00:00Z",
		})
	case rest == "/catalog" && b.catalogFaulted():
		b.mu.Lock()
		fault, hold := b.catalogFault, b.holdCatalog
		b.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(fault.status)
		body := map[string]any{"code": fault.status, "message": fault.message}
		if fault.reason != "" {
			body["data"] = map[string]any{"reason": map[string]any{"code": fault.reason}}
		}
		write(body)
		return
	case rest == "/catalog":
		// Two pages, so the page's "Show more" is exercised: the account has
		// more than one page of assets, as the operator's did (NEW_244D).
		if r.URL.Query().Get("cursor") == "page-2" {
			older := b.assetView()
			older["asset_id"], older["display_name"] = "older0000000001", "Older Coast"
			write(map[string]any{
				"api_version": aub.CompanionAPIVersion, "scope": "owned",
				"items": []map[string]any{older}, "has_more": false,
			})
			return
		}
		write(map[string]any{
			"api_version": aub.CompanionAPIVersion,
			"scope":       "owned",
			"items":       []map[string]any{b.assetView()},
			"has_more":    true,
			"next_cursor": "page-2",
		})
	case rest == b.assetPath():
		b.mu.Lock()
		hold := b.holdDetail
		b.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
			b.mu.Lock()
			asset = b.assetNow()
			b.mu.Unlock()
		}
		write(map[string]any{
			"api_version":    aub.CompanionAPIVersion,
			"asset":          b.assetView(),
			"revision_count": 1,
		})
	case rest == b.assetPath()+"/revisions":
		write(map[string]any{
			"api_version": aub.CompanionAPIVersion,
			"asset_type":  asset.assetType, "asset_id": asset.assetID,
			"revision_addressing": "revision_id",
			"items":               []map[string]any{b.revisionSummary()},
			"total":               1, "offset": 0, "has_more": false,
		})
	case rest == b.assetPath()+"/revisions/"+asset.revisionID,
		rest == b.assetPath()+"/revisions/"+aub.CurrentRevision:
		body := b.revisionSummary()
		body["api_version"] = aub.CompanionAPIVersion
		body["asset_type"] = asset.assetType
		body["asset_id"] = asset.assetID
		body["manifest_sha256"] = asset.manifestDigest()
		body["total_bytes"] = len(asset.body)
		body["files"] = []map[string]any{{
			"path": asset.fileName, "media_type": "text/plain",
			"bytes": len(asset.body), "sha256": asset.digest(),
		}}
		write(body)
	case strings.HasPrefix(rest, b.assetPath()+"/revisions/") && strings.Contains(rest, "/files/"):
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprint(len(asset.body)))
		_, _ = w.Write(asset.body)
	default:
		w.WriteHeader(http.StatusNotFound)
		write(map[string]any{"code": "not_found", "message": "no such route: " + rest})
	}
}

// textures, when set, replaces the default two-WAD bundle. A test that wants a
// refusal or a wrong revision sets it.
func (b *fixtureBackend) serveTextureExport(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.textureExports++
	refusal := b.textureRefusal
	outage := b.textureOutages > 0
	if outage {
		b.textureOutages--
	}
	b.mu.Unlock()
	if outage {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("Service Unavailable"))

		return
	}
	if refusal != 0 {
		w.WriteHeader(refusal)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": "This map's textures are not available to this account.",
			"data":    map[string]any{"reason": map[string]any{"code": "map_access_denied"}},
		})

		return
	}
	if r.Header.Get("Authorization") == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "unauthorized", "message": "no session"})

		return
	}
	mapID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/maps/"), "/texture-export")
	asset := b.assetNow()
	if mapID != asset.assetID {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"reason": map[string]any{"code": "map_not_found"}},
		})

		return
	}
	if raw := r.URL.Query().Get("revision"); raw != "" && raw != fmt.Sprint(asset.revision) {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": "This map's texture export is built from its current saved document.",
			"data":    map[string]any{"reason": map[string]any{"code": "revision_not_exportable"}},
		})

		return
	}
	bundle := b.textures
	if bundle == nil {
		bundle = fixtureTextureBundle(asset.assetID, asset.revision, true)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="fixture-textures.zip"`)
	_, _ = w.Write(bundle)
}

// q2AccountNamespace and q2AccountTexture are the account texture source the
// Quake II fixture map binds, and the one texture of it that it uses.
const (
	q2AccountNamespace = "aupq2test"
	q2AccountTexture   = q2AccountNamespace + "/red_0123"
)

// q2AccountWAL is that texture's bytes, as the export carries them.
var q2AccountWAL = q2fixture.WAL(q2AccountTexture)

// fixtureQ2TextureBundle builds a Quake II export the way AUB 1.2 builds one
// (seen live, Q2_015A): the account texture source the map binds, carried, with
// its binding; a namespace installed with the game, named and not sent; and so
// `compiler_ready: false`.
func fixtureQ2TextureBundle(mapID string, revision int, binding string) []byte {
	sum := sha256.Sum256(q2AccountWAL)
	file := map[string]any{"path": q2AccountTexture + ".wal", "source": q2AccountNamespace,
		"sha256": hex.EncodeToString(sum[:]), "bytes": len(q2AccountWAL)}
	manifest := map[string]any{
		"schema_version": texturebundle.Schema,
		"map_id":         mapID, "map_name": "q2room", "revision": revision, "game": "quake2",
		"requirements": []map[string]any{
			{"order": 0, "name": q2AccountNamespace, "game": "quake2", "kind": "folder", "origin": "user",
				"status": "resolved", "revision": 2, "included": true, "files": []any{file},
				"binding": map[string]any{"status": binding, "source_id": "src0000000001",
					"revision_id": "rev0000000002", "revision": 2}},
			{"order": 1, "name": "e1u1", "game": "quake2", "kind": "folder", "origin": "installed",
				"status": "resolved", "included": false, "files": []any{},
				"redistribution": map[string]any{"decision": "withheld", "reason": "undeclared"}},
		},
		"files":             []any{file},
		"compiler_ready":    false,
		"compiler_refusals": []string{"wad_inventory_incomplete", "wad_bytes_not_carried: e1u1"},
	}
	buffer := &bytes.Buffer{}
	writer := zip.NewWriter(buffer)
	add := func(name string, body []byte) {
		out, err := writer.Create(name)
		if err != nil {
			panic(err)
		}
		if _, err = out.Write(body); err != nil {
			panic(err)
		}
	}
	add(q2AccountTexture+".wal", q2AccountWAL)
	add(texturebundle.LicensesName, []byte("# Attribution\n"))
	encoded, err := json.Marshal(manifest)
	if err != nil {
		panic(err)
	}
	add(texturebundle.ManifestName, encoded)
	if err = writer.Close(); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

// fixtureTextureBundle builds a bundle the way AUB builds one: two declared
// WADs in the map's own order, each carried with its declared digest, plus the
// manifest and the licences document.
func fixtureTextureBundle(mapID string, revision int, ready bool) []byte {
	first := []byte("WAD2" + "first-wall-texture")
	second := []byte("WAD2" + "second-wall-texture")
	digest := func(body []byte) string {
		sum := sha256.Sum256(body)

		return hex.EncodeToString(sum[:])
	}
	files := []map[string]any{
		{"path": "first.wad", "source": "first.wad", "sha256": digest(first), "bytes": len(first)},
		{"path": "second.wad", "source": "second.wad", "sha256": digest(second), "bytes": len(second)},
	}
	manifest := map[string]any{
		"schema_version": texturebundle.Schema,
		"map_id":         mapID, "map_name": "First Coast", "revision": revision, "game": "quake1",
		"exported_at":   "2026-09-21T00:00:00Z",
		"wads_declared": []string{"first.wad", "second.wad"},
		"requirements": []map[string]any{
			{"order": 0, "name": "first.wad", "game": "quake1", "kind": "wad", "status": "resolved",
				"included": true, "files": files[0:1]},
			{"order": 1, "name": "second.wad", "game": "quake1", "kind": "wad", "status": "resolved",
				"included": true, "files": files[1:2]},
		},
		"files":             files,
		"compiler_ready":    ready,
		"compiler_refusals": []string{},
	}
	if !ready {
		manifest["compiler_refusals"] = []string{"wad_bytes_not_carried: quake101.wad"}
		manifest["unresolved"] = []string{"texture_source_installed: quake101.wad"}
	}

	buffer := &bytes.Buffer{}
	writer := zip.NewWriter(buffer)
	add := func(name string, body []byte) {
		out, err := writer.Create(name)
		if err != nil {
			panic(err)
		}
		if _, err = out.Write(body); err != nil {
			panic(err)
		}
	}
	add("first.wad", first)
	add("second.wad", second)
	add(texturebundle.LicensesName, []byte("# Attribution\n"))
	encoded, err := json.Marshal(manifest)
	if err != nil {
		panic(err)
	}
	add(texturebundle.ManifestName, encoded)
	if err = writer.Close(); err != nil {
		panic(err)
	}

	return buffer.Bytes()
}

// assetNow is the one asset as it is at this moment. A journey can save a new
// revision while the page is reading (NEW_380), so a reader takes a copy here and
// [fixtureBackend.setAsset] changes it, under a lock of their own: b.mu is held
// across a response, and these two are called from inside it too.
func (b *fixtureBackend) assetNow() fixtureAsset {
	b.assetMu.RLock()
	defer b.assetMu.RUnlock()
	return b.asset
}

func (b *fixtureBackend) setAsset(change func(*fixtureAsset)) {
	b.assetMu.Lock()
	defer b.assetMu.Unlock()
	change(&b.asset)
}

func (b *fixtureBackend) assetPath() string {
	asset := b.assetNow()
	return "/assets/" + asset.assetType + "/" + asset.assetID
}

func (b *fixtureBackend) revisionSummary() map[string]any {
	asset := b.assetNow()
	return map[string]any{
		"revision_id": asset.revisionID, "revision": asset.revision,
		"immutable": true, "content_sha256": asset.digest(),
		"author_user_id": "user1", "created_at": "2026-09-01T10:00:00Z",
		"kind": "full", "base_revision": 0,
	}
}

func (b *fixtureBackend) assetView() map[string]any {
	asset := b.assetNow()
	return map[string]any{
		"asset_type": asset.assetType, "asset_id": asset.assetID,
		"display_name": asset.name, "game": "quake1", "visibility": "private",
		"owner_user_id": "user1", "access_path": "owned", "role": "owner",
		"created_at": "2026-09-01T10:00:00Z", "revision_addressing": "revision_id",
		"current_revision": b.revisionSummary(),
	}
}

// --- the fixture machine ----------------------------------------------------

type machine struct {
	// statusDelay holds back /api/status from the page (browser journeys).
	statusDelay time.Duration

	t        *testing.T
	server   *Server
	backend  *fixtureBackend
	dir      string
	profiles string
	bindings string
	builds   string
	assets   string
	gameRoot string
	content  string
	settings config.Config
	// q2Vectors is the content root of the Quake II refusal harness
	// (leakrefusal_test.go), "" elsewhere.
	q2Vectors string
}

// newMachine is a clean machine with a backend, a toolchain and an engine
// available, and nothing set up: no session, no binding, no grant.
func newMachine(t *testing.T) *machine {
	t.Helper()
	dir := t.TempDir()
	m := &machine{
		t:        t,
		backend:  newFixtureBackend(t),
		dir:      dir,
		profiles: filepath.Join(dir, "profiles"),
		bindings: filepath.Join(dir, "bindings.json"),
		builds:   filepath.Join(dir, "builds"),
		assets:   filepath.Join(dir, "assets"),
		gameRoot: filepath.Join(dir, "quake"),
		content:  filepath.Join(dir, "project"),
	}
	for _, sub := range []string{m.profiles, m.builds, m.assets, m.content} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A game root that looks like an installed Quake, because the engine
	// profile's preflight checks for one.
	writeFixtureFile(t, filepath.Join(m.gameRoot, "id1", "pak0.pak"), "PACK")

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("locating the test binary: %v", err)
	}
	m.writeProfile("aucom.fixture.q1-engine.json", enginefixture.ProfileJSON)
	m.writeProfile("aucom.fixture.toolchain.json", fixtureToolJSON(self))
	m.writeProfile("aucom.fixture.pipeline.json", fixturePipelineJSON())

	settings := config.Default()
	settings.AUBBaseURL = m.backend.url()
	settings.JobsDir = filepath.Join(dir, "jobs")
	settings.ProfilesDir = m.profiles
	settings.AssetCacheDir = m.assets
	// The built-in leak tests pinned, as a user who chose them has: the leak
	// flow's tests are about the flow. Nothing pinned is its own test
	// (leakpipeline_test.go).
	settings.LeakTestPipelines = map[string]string{
		"quake1": "auto-pigeon.q1.leak-test", "quake2": "auto-pigeon.q2.leak-test", "quake3": "auto-pigeon.q3.leak-test"}
	m.settings = settings

	store, err := job.OpenStore(settings.JobsDir)
	if err != nil {
		t.Fatal(err)
	}
	service, err := job.NewService(job.Options{
		Store:   store,
		Catalog: job.NewCatalog(m.profiles),
		// binding.Lookup re-reads the file on every call, so a setup recorded
		// through the API is visible to the executor at once — which is the
		// whole of what "save the setup, then press Start" has to mean.
		Bindings: binding.Lookup(m.bindings),
		Logf:     func(format string, args ...any) { t.Logf("jobs: "+format, args...) },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := service.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close(); cancel() })

	client, err := aub.New(settings.AUBBaseURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(Options{
		Version:   "test",
		Config:    settings,
		Client:    client,
		Jobs:      service,
		Converter: canonicalOnlyConverter{},
		Paths: Paths{
			Profiles:   m.profiles,
			Bindings:   m.bindings,
			Builds:     m.builds,
			AssetCache: m.assets,
			ConfigDir:  filepath.Join(dir, "config"),
		},
		// A picker with no helpers installed, so no test ever opens a window on
		// anybody's desktop and the page falls back to its text fields — which
		// is also the machine a headless CI runner actually is.
		Picker: &pathpick.Picker{
			GOOS: runtime.GOOS,
			Look: func(string) (string, error) { return "", os.ErrNotExist },
		},
		UpdateConfig: func(mutate func(*config.Config) error) (config.Config, error) {
			current := m.settings
			if err := mutate(&current); err != nil {
				return config.Config{}, err
			}
			m.settings = current
			return current, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	m.server = server
	registry, err := tooluse.Open(filepath.Join(dir, "tools"))
	if err != nil {
		t.Fatal(err)
	}
	server.SetToolRegistry(registry)
	return m
}

func (m *machine) writeProfile(name string, document []byte) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.profiles, name), document, 0o600); err != nil {
		m.t.Fatal(err)
	}
}

func writeFixtureFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func encodeFixture(document map[string]any) []byte {
	body, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		panic(err)
	}
	return body
}

// fixtureToolJSON is a one-capability toolchain over the helper above.
func fixtureToolJSON(self string) []byte {
	return encodeFixture(map[string]any{
		"schema_version": "aucom.profile/1.1",
		"kind":           "tool",
		"id":             "aucom.fixture.toolchain",
		"version":        "1.0.0",
		"name":           "Fixture toolchain",
		"summary":        "A stand-in compiler, so the journey exercises the real executor.",
		"publisher":      map[string]any{"name": "Auto-Pigeon tests"},
		"license":        map[string]any{"spdx": "MIT", "name": "MIT"},
		"tool_version":   "0.0.0-fixture",
		"platforms": []map[string]any{
			{"platform": map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH}, "status": "supported"},
		},
		"acquisition": []map[string]any{
			{"mode": "user_path", "title": "Point at a copy you already have", "hint": "choose the test binary"},
		},
		// The roles are the REAL Quake 1 ones, not invented `fixture.*` ones.
		//
		// `AUCOM/AUT 246I` made the Build page classify an input from its
		// declared role — `q1.map.source` is a map, `q1.wad` is a texture
		// collection — and left this fixture declaring `fixture.map`, which
		// classifies as an ordinary file. The page then offered no "a map from
		// My Maps" option for it, and the browser journey's attempt to choose
		// one silently did nothing: it timed out at the command preview with no
		// input supplied. The fixture was the thing that was wrong.
		"capabilities": []map[string]any{
			{"id": "fixture.compile", "title": "Compile", "consumes": []string{"q1.map.source"},
				"produces": []string{"q1.bsp"}},
		},
		"executables": []map[string]any{
			{"name": "tool", "title": "The fixture program", "file": "tool{platform.exe_suffix}"},
		},
		"actions": []map[string]any{
			{
				"id": "compile", "title": "Compile", "capability": "fixture.compile",
				"executable": "tool",
				"args": []any{
					buildHelperFlag,
					// A conditional argument, so one fixture can be both the
					// compiler that works and the compiler that fails — and so
					// the command preview shows which arguments a build chose.
					map[string]any{"value": "--fail", "when": map[string]any{"option": "fail"}},
					// `-wadpath <directory>`, passed only when a texture folder
					// is set and as two argv elements, exactly as the real
					// `qbsp` takes it (`AUCOM/AUE/AUT 246I1`).
					map[string]any{"value": "-wadpath", "when": map[string]any{"root": "content_root"}},
					map[string]any{"value": "{root.content_root}", "when": map[string]any{"root": "content_root"}},
					"{input.source_map}", "{output.bsp}",
				},
				"working_dir": map[string]any{"root": "workspace"},
				"inputs": []map[string]any{
					{"name": "source_map", "title": "Source", "role": "q1.map.source",
						"required": true, "extensions": []string{".map"}},
				},
				"outputs": []map[string]any{
					{"name": "bsp", "title": "BSP", "role": "q1.bsp", "path": "{option.basename}.bsp"},
				},
				"options": []map[string]any{
					{"name": "basename", "title": "Name", "type": "text", "default": "level", "max_length": 64},
					{"name": "fail", "title": "Fail on purpose", "type": "bool", "default": "false"},
				},
				"diagnostics": []map[string]any{
					{"id": "wad", "match": "*** ERROR", "severity": "error",
						"message": "The compiler could not read something it needed."},
				},
				"roots": []map[string]any{
					{"role": "workspace", "access": "read_write", "purpose": "compile"},
					{"role": "content_root", "access": "read", "optional": true,
						"purpose": "find the texture WADs the map names"},
				},
				"timeout_seconds": 120,
			},
		},
	})
}

func fixturePipelineJSON() []byte {
	return encodeFixture(map[string]any{
		"schema_version": "aucom.profile/1.1",
		"kind":           "pipeline",
		"id":             "aucom.fixture.pipeline",
		"version":        "1.0.0",
		"name":           "Fixture build",
		"summary":        "One stage: compile a map source into a BSP.",
		"publisher":      map[string]any{"name": "Auto-Pigeon tests"},
		"license":        map[string]any{"spdx": "MIT", "name": "MIT"},
		// The family, so internal/profile classifies `q1.map.source` as a map
		// and `q1.wad` as a texture collection. Without it the Build page
		// offers an ordinary file picker for a map, which is what 246I fixed in
		// the classifier and left unfixed in this fixture.
		"game_profile": map[string]any{"slug": "quake1", "engine_family": "quake1"},
		"inputs": []map[string]any{
			{"name": "source_map", "title": "Map source", "role": "q1.map.source",
				"required": true, "extensions": []string{".map"}},
		},
		"steps": []map[string]any{
			{"id": "compile", "title": "Compile", "capability": "fixture.compile",
				"inputs": []map[string]any{{"name": "source_map", "from": "pipeline.source_map"}}},
		},
		"outputs": []map[string]any{
			{"name": "bsp", "title": "The compiled map", "role": "q1.bsp", "from": "compile.bsp"},
		},
	})
}

// --- helpers the journey tests use ------------------------------------------

func mustExecutable(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("locating the test binary: %v", err)
	}
	return self
}

// writeSourceMap is a map source on this machine, for the half of the journey
// that builds from a local file rather than from the backend.
func (m *machine) writeSourceMap() string {
	m.t.Helper()
	path := filepath.Join(m.content, "local.map")
	writeFixtureFile(m.t, path, "{ \"classname\" \"worldspawn\" }\n")
	return path
}

// bindExecutable records where one of a profile's programs is, the way the Run
// area's setup form does.
func (m *machine) bindExecutable(profileID, name, path string) {
	m.t.Helper()
	set, err := binding.LoadFile(m.bindings)
	if err != nil && !errorsIsNoFile(err) {
		m.t.Fatal(err)
	}
	catalog := job.NewCatalog(m.profiles)
	entry, err := catalog.Lookup(profileID)
	if err != nil {
		m.t.Fatal(err)
	}
	local, _ := set.Find(profileID)
	local.ProfileID = profileID
	local.ProfileVersion = entry.Profile.Metadata().Version
	local.ProfileDigest = entry.Digest
	local.Trust = entry.Trust
	local.Acquisition = "user_path"
	if local.Executables == nil {
		local.Executables = map[string]string{}
	}
	local.Executables[name] = path
	if local.Grant == nil {
		m.t.Fatalf("%s has no grant: bind the executable after approving it, as the page does", profileID)
	}
	if err := set.Put(local); err != nil {
		m.t.Fatal(err)
	}
	if err := binding.SaveFile(m.bindings, set); err != nil {
		m.t.Fatal(err)
	}
}

func errorsIsNoFile(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no binding file")
}

// waitForBuild polls the build until it stops being live, the way the page does.
func (m *machine) waitForBuild(id string) map[string]any {
	m.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		status, body := m.call(http.MethodGet, "/api/v1/build/runs/"+id, nil)
		if status != http.StatusOK {
			m.t.Fatalf("reading build %s = %d: %v", id, status, body["error"])
		}
		manifest, _ := body["manifest"].(map[string]any)
		if body["live"] != true {
			// Not live is a claim that the manifest beside it is the final
			// one. An answer that says both "over" and "running" is the
			// server's defect (NEW_323B), and is reported as that rather than
			// handed to the caller as a build in an impossible state.
			if state, _ := manifest["state"].(string); state == "running" || state == "queued" || state == "" {
				m.t.Fatalf("build %s was answered live=%v with a manifest that says %q", id, body["live"], state)
			}
			return manifest
		}
		if time.Now().After(deadline) {
			m.t.Fatalf("build %s did not finish: %v", id, manifest["state"])
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (m *machine) waitForJob(id string) map[string]any {
	m.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		status, body := m.call(http.MethodGet, "/api/v1/jobs/"+id, nil)
		if status != http.StatusOK {
			m.t.Fatalf("reading job %s = %d: %v", id, status, body["error"])
		}
		state, _ := body["state"].(string)
		switch state {
		case "succeeded", "failed", "cancelled", "interrupted":
			return body
		}
		if time.Now().After(deadline) {
			m.t.Fatalf("job %s stayed %s", id, state)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// findItem picks one row out of an `items` list by a field, and fails with the
// ids it did see — a test that only says "not found" makes somebody re-run it
// with a print statement.
func findItem(t *testing.T, body map[string]any, field, want string) map[string]any {
	t.Helper()
	items, _ := body["items"].([]any)
	seen := make([]string, 0, len(items))
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		value, _ := item[field].(string)
		seen = append(seen, value)
		if value == want {
			return item
		}
	}
	t.Fatalf("no item has %s=%q; the list has %v", field, want, seen)
	return nil
}

// restart is a second Server over the same directories and the same saved
// configuration — which is what a restart of the Companion is.
//
// The executor is the same one: a second job service over one store would be
// two processes claiming the same jobs, which is not what a restart is and is
// not something this test should invent.
func (m *machine) restart() *machine {
	m.t.Helper()
	client, err := aub.New(m.settings.AUBBaseURL, nil)
	if err != nil {
		m.t.Fatal(err)
	}
	client.SetToken(m.settings.Session.Token)
	server, err := NewServer(Options{
		Version:   "test",
		Config:    m.settings,
		Client:    client,
		Jobs:      m.server.jobs,
		Converter: canonicalOnlyConverter{},
		Paths: Paths{
			Profiles:   m.profiles,
			Bindings:   m.bindings,
			Builds:     m.builds,
			AssetCache: m.assets,
		},
		Picker: &pathpick.Picker{
			GOOS: runtime.GOOS,
			Look: func(string) (string, error) { return "", os.ErrNotExist },
		},
		UpdateConfig: func(mutate func(*config.Config) error) (config.Config, error) {
			var current config.Config
			return current, mutate(&current)
		},
	})
	if err != nil {
		m.t.Fatal(err)
	}
	m.t.Cleanup(server.Close)

	next := *m
	next.server = server
	if registry, err := m.server.toolRegistry(); err == nil {
		server.SetToolRegistry(registry)
	}
	return &next
}

// jobIDs is every job the store holds, in the order the API reports them.
func (m *machine) jobIDs() []string {
	m.t.Helper()
	status, body := m.call(http.MethodGet, "/api/v1/jobs", nil)
	if status != http.StatusOK {
		m.t.Fatalf("listing jobs = %d", status)
	}
	items, _ := body["items"].([]any)
	ids := make([]string, 0, len(items))
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		id, _ := item["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// canonicalOnlyConverter is the machine's converter: what a Companion with no
// converter answers — unavailable, ErrNoConverter for every command — except
// `canonical-map`, which a build of a map from Auto-Pigeon runs before staging
// it (internal/build mapconfine.go, NEW_434) and which fixtureCanonicalMap
// stands in for. A test that converts APMaps sets fixtureConverter instead.
type canonicalOnlyConverter struct{}

func (canonicalOnlyConverter) Run(_ context.Context, subcommand string, args ...string) ([]byte, error) {
	if subcommand == "canonical-map" {
		return fixtureCanonicalMap(args...)
	}
	return nil, converter.ErrNoConverter
}

func (canonicalOnlyConverter) Available() bool { return false }

func (canonicalOnlyConverter) Provenance() converter.Provenance { return converter.Provenance{} }
