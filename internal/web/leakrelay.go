package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/aub"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/build"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/fsshare"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/job"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakintent"
)

// What the editor is told, and what a build remembers about returning its
// result (`NEW_307W`).
//
// The editor tab that asked for a leak test cannot ask this program anything: a
// page may not call the reader's loopback. So this program says what it is
// doing to the account's own server, one small status at a time, and the editor
// reads that. It is progress and never evidence — the result bundle is still
// the only thing the editor imports — and a status that cannot be sent (signed
// out, AUB away) is simply not sent: nothing here waits on it or fails for it.

// The states AUB's relay accepts. The stage beside one says what it is doing.
const (
	leakReceived     = "received"
	leakReviewing    = "reviewing"
	leakBuilding     = "building"
	leakReturning    = "returning"
	leakReturned     = "returned"
	leakReturnFailed = "return_failed"
	leakDismissed    = "dismissed"
	leakBlocked      = "blocked"
)

// reportLeakStatus tells the editor's tab, through AUB, what happened to its
// request. Best effort: it returns at once and its failure changes nothing.
// The sending, the retrying and the order are leaksender.go's.
func (s *Server) reportLeakStatus(link aub.LeakTestLink, state, stage, buildID string) {
	s.leaks.report(link, state, truncateLeakStage(stage), buildID, state == leakReceived)
}

// reportLeakOpening is what the watch says about a request this machine holds:
// `received` for one nobody has opened, and `reviewing` for one a person did
// (NEW_1255, AUCOM #48). The sender's table is memory, so after a restart this
// is the first thing said about every held request, with a newer sequence than
// anything AUB holds; saying `received` there moved a request the editor had
// been told was being reviewed back a step. It is still an opening status: a
// request already said, or building, keeps what it has.
func (s *Server) reportLeakOpening(item leakintent.Pending) {
	state := leakReceived
	if item.ReviewedAt != nil {
		state = leakReviewing
	}
	s.leaks.report(item.Request, state, "", "", true)
}

// truncateLeakStage keeps a stage inside AUB's limit, which counts characters:
// cutting bytes could split one and send text AUB cannot read.
func truncateLeakStage(stage string) string {
	stage = strings.ToValidUTF8(stage, "\uFFFD")
	if utf8.RuneCountInString(stage) <= leakStageLimit {
		return stage
	}
	return string([]rune(stage)[:leakStageLimit])
}

// leakStageLimit is AUB's `maxLeakStatusStage`.
const leakStageLimit = 120

// leakSession is the account this program would post as right now.
func (s *Server) leakSession() leakSession {
	s.adoptSessionFromDisk()
	s.mu.RLock()
	client, session := s.client, s.settings.Session
	s.mu.RUnlock()
	if client == nil {
		return leakSession{}
	}
	// The token is read ONCE. That reading is what is judged here, what the
	// sender compares, and what Send puts on the wire — so whatever the session
	// becomes a moment later, an attempt is sent as the session it was admitted
	// under and as no other (NEW_323B).
	token := client.Token()
	// An expired token is no session: posting with it would only be refused.
	if token == "" || aub.TokenExpired(token, time.Now()) {
		return leakSession{}
	}
	return leakSession{Server: client.BaseURL(), UserID: session.UserID, Token: token,
		Send: func(ctx context.Context, requestID string, status aub.LeakStatus) error {
			return client.PublishLeakStatusAs(ctx, token, requestID, status)
		}}
}

// reportLeakBuild says which step of a leak build is running, and every step
// the build will run: `<step> of <step>,<step>,…` (NEW_340A). A pinned pipeline
// may run more than the compile stage a leak test needs, and the editor says
// so instead of promising one stage. The editor reads the bare step of an older
// Companion as before.
func (s *Server) reportLeakBuild(link aub.LeakTestLink, manifest *build.Manifest) {
	if manifest == nil || manifest.State.Terminal() {
		return
	}
	stage := "starting"
	ids := make([]string, 0, len(manifest.Steps))
	for _, step := range manifest.Steps {
		if step.State == job.Running && stage == "starting" {
			stage = step.ID
		}
		ids = append(ids, step.ID)
	}
	s.reportLeakStatus(link, leakBuilding, leakBuildStage(stage, ids), manifest.BuildID)
}

// leakBuildStage is `<current> of <all>`, inside AUB's 120 characters: a list
// too long for it is cut, never the current step.
func leakBuildStage(current string, ids []string) string {
	stage := current + " of " + strings.Join(ids, ",")
	if utf8.RuneCountInString(stage) > leakStageLimit {
		return current
	}
	return stage
}

// handleLeakTestRequest is every pending request as this machine holds it,
// oldest first, and nothing else: no AUB call, so an open page can ask every
// couple of seconds whether a link arrived. The first time a request is seen
// it is acknowledged to the editor — each request, by its own id (NEW_502).
// The newest is also said at the top level, as before, for a page that knows
// only one.
func (s *Server) handleLeakTestRequest(w http.ResponseWriter, _ *http.Request) {
	dir, err := s.configDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	path, now := leakintent.Path(dir), time.Now().UTC()
	list, err := leakintent.List(path, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// A used link delivered again (NEW_508, issue #20): never pending, and
	// said beside whatever is, so the click is answered with the test that ran.
	repeat, _ := leakintent.Repeated(path, now)
	held := make(map[string]bool, len(list))
	for _, item := range list {
		held[item.Request.RequestID] = true
	}
	// A request that was only received or reviewed and is no longer held has
	// expired or been dismissed, so its line is no longer kept alive.
	s.leaks.nothingPending(held)
	if len(list) == 0 {
		answer := map[string]any{"pending": false, "requests": []any{}}
		if repeat != nil {
			answer["repeat"] = repeat
		}
		writeJSON(w, http.StatusOK, answer)
		return
	}
	entries := make([]map[string]any, 0, len(list))
	for _, item := range list {
		request := item.Request
		if request.RequestID == "" {
			// A link with no request id (AUCOM #22, NEW_503): hand-made, or from
			// an editor older than request ids. Nothing can be built for it —
			// a build answers a request BY ITS ID — and nothing can be returned
			// or relayed. It is listed so the person sees it and can dismiss it
			// (`without_id`), never as a request a page may prepare.
			entries = append(entries, map[string]any{
				"request_id": "", "asset_id": request.AssetID, "revision": request.Revision,
				"content_sha256": request.ContentSHA256, "received_at": item.ReceivedAt,
				"malformed": "no_request_id",
			})
			continue
		}
		s.reportLeakStatus(request, leakReceived, "", "")
		s.acknowledgeHandoff(aub.HandoffLeakTest, request.RequestID, request.AssetID, request.Revision, request.ContentSHA256,
			item.ReceivedAt, item.LaunchedByVersion)
		// `relay` is whether the editor has been told: a request this machine
		// holds and the editor has not heard about are different facts.
		entries = append(entries, map[string]any{
			"request_id": request.RequestID, "asset_id": request.AssetID, "revision": request.Revision,
			"content_sha256": request.ContentSHA256, "received_at": item.ReceivedAt,
			"relay": s.leaks.view(request.RequestID),
		})
	}
	answer := map[string]any{"pending": true, "requests": entries}
	for key, value := range entries[len(entries)-1] {
		answer[key] = value
	}
	if repeat != nil {
		answer["repeat"] = repeat
	}
	writeJSON(w, http.StatusOK, answer)
}

// pendingLeakRequest is the pending request with this id, or nil.
func (s *Server) pendingLeakRequest(requestID string) *aub.LeakTestLink {
	dir, err := s.configDir()
	if err != nil || requestID == "" {
		return nil
	}
	item, err := leakintent.Get(leakintent.Path(dir), requestID, time.Now().UTC())
	if err != nil || item == nil {
		return nil
	}
	request := item.Request
	return &request
}

// handleLeakTestReviewing records that a person opened the review. It starts
// nothing; the editor is told its request is being looked at.
func (s *Server) handleLeakTestReviewing(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"request_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	request := s.pendingLeakRequest(body.RequestID)
	if request == nil {
		writeError(w, http.StatusConflict, errors.New("that leak request is no longer pending; ask the editor again"))
		return
	}
	// Kept with the request, so a restart of this program does not forget it.
	// A store that cannot be written costs only that: the editor is still told.
	if dir, err := s.configDir(); err == nil {
		_, _ = leakintent.MarkReviewed(leakintent.Path(dir), body.RequestID, time.Now().UTC())
	}
	s.reportLeakStatus(*request, leakReviewing, "", "")
	writeJSON(w, http.StatusOK, map[string]any{"reviewing": true})
}

// --- returning the result ---------------------------------------------------

// leakReturnFile is kept in the build's own directory: which request the build
// answers and how returning its result went. The compiler's verdict is the
// manifest's; this is only the delivery, so a failed delivery can be retried
// without compiling anything again.
const leakReturnFile = "leak-return.json"

const leakReturnSchema = "aucom.leak-return/1.0"

type leakReturn struct {
	SchemaVersion string           `json:"schema_version"`
	Request       aub.LeakTestLink `json:"request"`
	// State is `pending` while the build runs, then `sending`, `returned` or
	// `failed` — or `blocked`: the build stopped before its compiler ran, so
	// there is no result and never will be, and the editor is told why instead
	// (NEW_515). A `blocked` record is never sent again as a result.
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Reason is the `blocked` status's stage token, for a `blocked` record.
	Reason string `json:"reason,omitempty"`
	// EditorURL is the way back to the editor on this request's saved
	// revision, as AUB's receipt gave it and only once VerifyEditorReturn
	// accepted it (AUCOM #37). EditorRefused is why a receipt's address was
	// not kept — `missing` when it named none. Both are absent from a record
	// written before NEW_633, which reads as `missing`.
	EditorURL     string    `json:"editor_url,omitempty"`
	EditorRefused string    `json:"editor_refused,omitempty"`
	Attempts      int       `json:"attempts"`
	UpdatedAt     time.Time `json:"updated_at"`
}

var leakReturnLock sync.Mutex

func (s *Server) leakReturnPath(buildID string) (string, error) {
	dir, err := s.buildsDir()
	if err != nil {
		return "", err
	}
	if _, err := build.Find(dir, buildID); err != nil {
		return "", err
	}
	return filepath.Join(dir, buildID, leakReturnFile), nil
}

func (s *Server) readLeakReturn(buildID string) (*leakReturn, error) {
	path, err := s.leakReturnPath(buildID)
	if err != nil {
		return nil, err
	}
	raw, err := fsshare.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record leakReturn
	if json.Unmarshal(raw, &record) != nil || record.SchemaVersion != leakReturnSchema || record.Request.RequestID == "" {
		return nil, errors.New("this build's return record cannot be read")
	}
	return &record, nil
}

func (s *Server) writeLeakReturn(buildID string, record leakReturn) error {
	path, err := s.leakReturnPath(buildID)
	if err != nil {
		return err
	}
	record.SchemaVersion, record.UpdatedAt = leakReturnSchema, time.Now().UTC()
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	return writeLeakReturnFile(path, raw)
}

// writeLeakReturnFile replaces the return record, which the page may be
// reading at that moment, so the new record is written beside it and renamed
// over it: truncating it in place let a reader see part of one (#60).
func writeLeakReturnFile(path string, raw []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) // No-op after the rename.
	_, err = temp.Write(raw)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return fsshare.Replace(temp.Name(), path)
}

// deliverLeakResult returns a finished build's result to the editor and
// records how that went. It never compiles: a retry sends the same result of
// the same build, and AUB treats identical bytes as the same delivery.
func (s *Server) deliverLeakResult(buildID string, request aub.LeakTestLink) leakReturn {
	leakReturnLock.Lock()
	defer leakReturnLock.Unlock()
	record := leakReturn{Request: request, State: "sending"}
	if previous, err := s.readLeakReturn(buildID); err == nil && previous != nil {
		record.Attempts = previous.Attempts
	}
	record.Attempts++
	_ = s.writeLeakReturn(buildID, record)
	// A build that was cancelled before its compiler printed anything has no
	// result, and sending one again will not make one: the editor is told the
	// build was stopped, which ends its wait, rather than that a return failed.
	if s.leakBuildCancelledSilent(buildID) {
		record.State, record.Reason = leakReturnBlocked, leakStageCancelled
		record.Error = "the build was cancelled before the compiler printed anything, so there is no result to return"
		s.reportLeakStatus(request, leakBlocked, leakStageCancelled, buildID)
		_ = s.writeLeakReturn(buildID, record)
		return record
	}
	// A build refused before its compile step started — the map names an
	// external map file, the converter would not check it, a game folder is
	// missing — has no result either, and a retry of the delivery could only
	// fail the same way (AUCOM #44: it reached the editor as `return_failed:
	// the build has no pinned AUB map source`, with a Retry that could not
	// help). The editor is told the test could not run, and why, as the
	// terminal `blocked` it already knows; nothing is fabricated in place of
	// the result, and the map is never called sealed (NEW_515).
	if reason, refused := s.leakNotCompiled(buildID); refused {
		record.State, record.Reason = leakReturnBlocked, reason
		record.Error = "the build stopped before its compiler ran, so there is no result to return"
		s.reportLeakStatus(request, leakBlocked, reason, buildID)
		_ = s.writeLeakReturn(buildID, record)
		return record
	}
	s.reportLeakStatus(request, leakReturning, "", buildID)
	if receipt, err := s.publishLeakResultReceipt(buildID, request.RequestID); err != nil {
		record.State, record.Error = "failed", err.Error()
		s.reportLeakStatus(request, leakReturnFailed, record.Error, buildID)
	} else {
		record.State = "returned"
		// The way back to the editor, only as the signed-in server gave it
		// in the answer to this delivery and only when it names exactly this
		// request (AUCOM #37). Nothing is derived from the link's text.
		record.EditorURL, record.EditorRefused = aub.VerifyEditorReturn(receipt.EditorReturnURL, request, receipt.RequestID, receipt.server)
		s.reportLeakStatus(request, leakReturned, "", buildID)
	}
	_ = s.writeLeakReturn(buildID, record)
	return record
}

// leakStageCancelled is the stage of a `blocked` status for a build somebody
// stopped before there was anything to return. A token: the editor has a
// translated line for it.
const leakStageCancelled = "build_cancelled"

// leakReturnBlocked is a leak-return record whose build has nothing to
// return; the editor was told why with a `blocked` status.
const leakReturnBlocked = "blocked"

// leakStageNotCompiled is the stage of a `blocked` status for a build that
// stopped before its compile step and recorded no class of failure.
const leakStageNotCompiled = "not_compiled"

// leakNotCompiled reports a leak-test build that ended before its compile
// step started, and the stage token the editor is told. Cancelled there, it is
// `build_cancelled`, as a silent cancel is — a cancel is never reported as a
// refusal. Failed there, it is the build's failure class (internal/failure —
// `map_external_file`, `map_refused`, `converter_unavailable`, …), a token
// the code that refused it attached and never read off a sentence. A build
// whose compile step ran — whatever it printed — is not this: its log is the
// result, or its delivery can fail and be retried.
func (s *Server) leakNotCompiled(buildID string) (string, bool) {
	dir, err := s.buildsDir()
	if err != nil {
		return "", false
	}
	manifest, err := build.Find(dir, buildID)
	if err != nil || (manifest.State != job.Failed && manifest.State != job.Cancelled) {
		return "", false
	}
	_, binding, isLeakTest := leakBindingFor(manifest)
	if !isLeakTest {
		return "", false
	}
	for _, step := range manifest.Steps {
		if step.ID != binding.CompileStep {
			continue
		}
		if !step.Skipped || step.State != "" {
			return "", false
		}
		if manifest.State == job.Cancelled {
			return leakStageCancelled, true
		}
		if leakStageToken.MatchString(manifest.FailureClass) {
			return manifest.FailureClass, true
		}
		return leakStageNotCompiled, true
	}
	return "", false
}

// leakStageToken is the shape of a failure class sent as a stage: a token, so
// nothing a map or a tool printed ever travels in it.
var leakStageToken = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// leakBuildCancelledSilent reports a cancelled leak-test build that left no
// compiler text.
func (s *Server) leakBuildCancelledSilent(buildID string) bool {
	dir, err := s.buildsDir()
	if err != nil {
		return false
	}
	manifest, err := build.Find(dir, buildID)
	if err != nil || manifest.State != job.Cancelled {
		return false
	}
	_, err = s.buildLeakResult(buildID)
	return errors.Is(err, errNoLeakLog)
}

// handleLeakTestReturn says how returning a build's result went.
func (s *Server) handleLeakTestReturn(w http.ResponseWriter, r *http.Request) {
	record, err := s.readLeakReturn(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if record == nil {
		writeJSON(w, http.StatusOK, map[string]any{"requested": false})
		return
	}
	if record.State == leakReturnBlocked && time.Since(record.UpdatedAt) < leakTrackedLifetime {
		// The terminal status lives in the sender's memory until AUB accepts
		// it. Said again here — the same status, which the sender sends only
		// if it does not already hold it — a Companion restarted before AUB
		// took it still tells the editor, with no build and no result.
		s.reportLeakStatus(record.Request, leakBlocked, record.Reason, r.PathValue("id"))
	}
	answer := map[string]any{
		"requested": true, "state": record.State, "error": record.Error, "attempts": record.Attempts,
		"updated_at": record.UpdatedAt, "request_id": record.Request.RequestID,
		"asset_id": record.Request.AssetID, "revision": record.Request.Revision,
	}
	if record.State == leakReturnBlocked {
		// Whether the editor has been told yet: `blocked` is said to it, and
		// nothing is offered to send again.
		answer["reason"], answer["relay"] = record.Reason, s.leaks.view(record.Request.RequestID)
	}
	if record.State == "returned" {
		// The way back to the editor (AUCOM #37): `verified` with the address
		// only when the stored one still names exactly this request — a file
		// edited on disk is checked again — else `missing` or `refused` and
		// why, and the page keeps its sentence.
		answer["editor_return"] = "missing"
		if record.EditorURL != "" {
			if address, refused := aub.VerifyEditorReturn(record.EditorURL, record.Request, record.Request.RequestID, ""); refused == "" {
				answer["editor_return"], answer["editor_url"] = "verified", address
			} else {
				answer["editor_return"], answer["editor_refused"] = "refused", refused
			}
		} else if record.EditorRefused != "" && record.EditorRefused != aub.EditorReturnMissing {
			answer["editor_return"], answer["editor_refused"] = "refused", record.EditorRefused
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// handleLeakTestReturnRetry sends a finished build's result again.
func (s *Server) handleLeakTestReturnRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	record, err := s.readLeakReturn(id)
	if err != nil || record == nil {
		writeError(w, http.StatusConflict, errors.New("this build was not started for an editor's leak request, so there is nowhere to return it"))
		return
	}
	if record.State == "pending" || record.State == "sending" {
		writeError(w, http.StatusConflict, errors.New("this build's result is not ready to be sent again yet"))
		return
	}
	if record.State == leakReturnBlocked {
		// There is no result to send. The editor's `blocked` is said again —
		// the same status, by the sender — and nothing is compiled or sent.
		s.leaks.retryNow(record.Request.RequestID)
		s.reportLeakStatus(record.Request, leakBlocked, record.Reason, id)
		writeJSON(w, http.StatusConflict, map[string]any{"requested": true, "state": record.State,
			"reason": record.Reason, "code": "not_compiled",
			"error": "this test stopped before its compiler ran, so there is no result to send; the editor is told why"})
		return
	}
	// A person asked: a status held back by a refused session is tried again.
	s.leaks.retryNow(record.Request.RequestID)
	after := s.deliverLeakResult(id, record.Request)
	if after.State != "returned" {
		writeError(w, http.StatusBadGateway, errors.New(after.Error))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requested": true, "state": after.State, "attempts": after.Attempts})
}
