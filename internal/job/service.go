package job

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/artifactcheck"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// The service: one queue, one set of workers, one place a job's state changes.
//
// Everything that runs a program in this repository goes through Submit. There
// is no second path for a built-in profile, none for the CLI, none for the GUI,
// and none for "just this once". That is what makes the guarantees in this
// package worth stating: a rule the executor enforces is a rule that holds,
// rather than a rule that holds on the path somebody remembered to route
// through it.

// defaultQueueDepth bounds how many jobs may be waiting. A local build tool is
// not a job server; a queue deeper than this is a caller in a loop, and telling
// them so immediately is better than accepting work nobody is waiting for.
const defaultQueueDepth = 256

// BindingLookup returns the local binding for a profile: where its executables
// are on this machine, which roots it may reach, and what the user granted.
//
// A function rather than a store, because the job service has no business
// knowing what file bindings live in. The CLI reads one path, the server
// another, and a test supplies a value directly.
type BindingLookup func(profileID string) (binding.LocalBinding, bool)

// Options configures a Service.
type Options struct {
	Store   *Store
	Catalog Catalog
	// Bindings resolves a profile's local installation. Nil means no bindings
	// are recorded, which is the state of a fresh machine: a job then depends
	// entirely on what its request supplies.
	Bindings BindingLookup
	// Concurrency is how many jobs run at once. Zero picks a default from the
	// machine.
	Concurrency int
	// QueueDepth bounds the waiting jobs. Zero means defaultQueueDepth.
	QueueDepth int
	// MaxTimeout caps what an action may ask for. Zero means no cap beyond the
	// action's own.
	MaxTimeout time.Duration
	// ToolTimeout replaces the hour a tool job gets when its action declares
	// no timeout. Zero keeps the hour. It never applies to an engine session,
	// which has no default bound at all (see [execution.timeout]); it exists
	// so a test can show that a tool still expires and a session does not.
	ToolTimeout time.Duration
	// Secrets supplies literal strings that must never reach a log or a record
	// — the AUB session token, when there is one. A function rather than a
	// value so the service never holds a credential of its own, and so a token
	// that changes mid-session is redacted with its current value.
	Secrets func() []string
	// LookupEnv reads the Companion's own environment, for the names an action
	// declared as inherited. Nil means os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// KeepWorkspace keeps a successful job's scratch directory. Failed and
	// interrupted jobs always keep theirs.
	KeepWorkspace bool
	// Logf receives one line per lifecycle event. Nil discards them.
	Logf func(format string, args ...any)
	// OnFinished is told about every job that reaches a terminal state, with a
	// copy of the record and the correlation id its submitter carried ("" when
	// none). It is how a failure is reported as an incident without this
	// package knowing incidents exist. Called synchronously from the worker,
	// so it must not block; nil means nobody is listening.
	OnFinished func(j *Job, correlationID string)
	// RecordFacts keeps what a profile's programs said about themselves when
	// asked (compat.go), so the answer survives this process. Nil keeps them
	// in memory only, which is right for a test and for a store with no
	// binding file.
	RecordFacts func(profileID string, facts map[string]binding.ExecutableFact) error
	// VerifyProgram is asked about a program before it is run or its answer is
	// believed: a managed installation's files must still be the ones its
	// archive listed (AUCOM #58). Nil asks nothing.
	VerifyProgram func(path string) error
	// ProgramEvidence is VerifyProgram that also answers with the digest of the
	// bytes it checked, which the job's record then carries (AUCOM #14). When
	// both are set this one is used. Nil falls back to VerifyProgram, which
	// records nothing.
	ProgramEvidence func(path string) (ProgramEvidence, error)
}

// Service is the job runtime.
type Service struct {
	// openSidecar opens a transcript another process may be writing.
	openSidecar func(path string) (*os.File, error)
	store       *Store
	catalog     Catalog
	bindings    BindingLookup
	concurrency int
	maxTimeout  time.Duration
	toolTimeout time.Duration
	secrets     func() []string
	lookupEnv   func(string) (string, bool)
	now         func() time.Time
	keep        bool
	logf        func(string, ...any)
	onFinished  func(*Job, string)
	recordFacts func(string, map[string]binding.ExecutableFact) error
	// verifyProgram is [Options.ProgramEvidence] or [Options.VerifyProgram];
	// its evidence is nil for the latter.
	verifyProgram func(string) (*ProgramEvidence, error)

	queue chan string

	mu sync.Mutex
	// mirrors carries a live output writer for a job submitted by something
	// that is watching it. Not persisted, and dropped when the job ends.
	mirrors map[string]io.Writer
	// owned is the ids this process is responsible for right now. The
	// heartbeat walks this rather than the store: a store with a thousand
	// finished jobs would otherwise be re-read from disk every two seconds to
	// find the two that are running.
	owned map[string]bool
	// correlations holds the correlation id a submission carried, by job id,
	// until the job finishes. Memory only: see Request.CorrelationID.
	correlations map[string]string
	// failureOwners holds a submission's FailureReportedBy, by job id, for
	// the same reason correlations does: it is not on the stored record.
	failureOwners map[string]string
	// live holds a running job's two captures, so its output can be read while
	// it is still being written (output.go). Dropped once the job is recorded
	// as finished, after which the stored logs are the answer.
	live map[string]*liveCaptures
	// samplers holds a running tool's CPU and memory sampler, one per job,
	// whoever is watching (resources.go). Dropped with live.
	samplers map[string]*sampler
	// facts is what programs said about themselves in this process, by
	// [factKey]. It is what makes an answer for a path a job overrode — which
	// no binding holds — usable twice, and it never outlives the process.
	facts  map[string]binding.ExecutableFact
	closed bool

	workers sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
	started bool

	// beat and recoverEvery pace the heartbeat loop: heartbeatInterval and
	// recoverEveryTicks, unless a test of the periodic recovery pass set them
	// before Start.
	beat         time.Duration
	recoverEvery int

	// beforeSamplerRegistered is a test seam: called, with the job id, after
	// the sampler of a job's program exists and before it is registered and
	// Running is published, so a test can hold that moment still and look at
	// what a reader sees. Nil in production.
	beforeSamplerRegistered func(id string)
}

// NewService builds a service. It does not start workers; see [Service.Start].
func NewService(options Options) (*Service, error) {
	if options.Store == nil {
		return nil, errors.New("job: the service needs a store")
	}
	if options.Catalog == nil {
		return nil, errors.New("job: the service needs a profile catalog")
	}
	concurrency := options.Concurrency
	if concurrency <= 0 {
		// Map compilers are already threaded, so running many at once mostly
		// makes each slower. Two is enough for the case this is really for:
		// a build in progress while the user starts another.
		concurrency = 2
		if runtime.NumCPU() >= 8 {
			concurrency = 4
		}
	}
	depth := options.QueueDepth
	if depth <= 0 {
		depth = defaultQueueDepth
	}
	service := &Service{
		store:         options.Store,
		catalog:       options.Catalog,
		bindings:      options.Bindings,
		concurrency:   concurrency,
		maxTimeout:    options.MaxTimeout,
		toolTimeout:   options.ToolTimeout,
		secrets:       options.Secrets,
		lookupEnv:     options.LookupEnv,
		now:           options.Now,
		keep:          options.KeepWorkspace,
		openSidecar:   openShared,
		logf:          options.Logf,
		onFinished:    options.OnFinished,
		recordFacts:   options.RecordFacts,
		verifyProgram: verifierFor(options),
		facts:         map[string]binding.ExecutableFact{},
		queue:         make(chan string, depth),
		mirrors:       map[string]io.Writer{},
		owned:         map[string]bool{},
		correlations:  map[string]string{},
		failureOwners: map[string]string{},
		live:          map[string]*liveCaptures{},
		samplers:      map[string]*sampler{},
	}
	if service.lookupEnv == nil {
		service.lookupEnv = os.LookupEnv
	}
	if service.now == nil {
		service.now = func() time.Time { return time.Now().UTC() }
	}
	if service.logf == nil {
		service.logf = func(string, ...any) {}
	}
	return service, nil
}

// Store is the service's job store, for readers that only need to look.
func (s *Service) Store() *Store { return s.store }

// Catalog is the service's profile catalog.
func (s *Service) Catalog() Catalog { return s.catalog }

// Start recovers abandoned jobs and launches the workers.
//
// Recovery first, and always before the first job is accepted: a store still
// claiming that something is running is a store whose next reader would believe
// it. See [Store.Recover].
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("job: the service is already started")
	}
	s.started = true
	s.mu.Unlock()

	recovered, err := s.store.Recover(s.now())
	if err != nil {
		return err
	}
	for _, r := range recovered {
		s.logRecovery(r)
	}

	s.ctx, s.cancel = context.WithCancel(ctx)
	for i := 0; i < s.concurrency; i++ {
		s.workers.Add(1)
		go s.worker()
	}
	s.workers.Add(1)
	go s.heartbeat()
	return nil
}

// Close stops accepting work, takes down anything running, and waits.
//
// A job stopped this way is [Interrupted], not [Failed]: the reason it stopped
// was this program shutting down, and recording it as the tool's failure would
// be blaming the wrong one.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.queue)
	s.mu.Unlock()

	if s.cancel != nil {
		s.cancel()
	}
	s.workers.Wait()
	return nil
}

// heartbeat keeps this process's claim on the jobs it owns fresh, so another
// process's recovery pass leaves them alone. See [Store.Recover].
func (s *Service) heartbeat() {
	defer s.workers.Done()
	beat, every := heartbeatInterval, recoverEveryTicks
	if s.beat > 0 {
		beat = s.beat
	}
	if s.recoverEvery > 0 {
		every = s.recoverEvery
	}
	ticker := time.NewTicker(beat)
	defer ticker.Stop()
	tick := 0
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			ids := make([]string, 0, len(s.owned))
			for id := range s.owned {
				ids = append(ids, id)
			}
			s.mu.Unlock()
			for _, id := range ids {
				_ = s.store.Heartbeat(id, s.now())
			}
			// Recovery is not only a start-up act. A Companion restarted within
			// heartbeatStale of a crash found the crashed one's claim still
			// fresh and left the job `running` until the next restart, however
			// long that was (NEW_244D). Jobs this process supervises heartbeat
			// every tick above and are never stale here.
			if tick++; tick%every == 0 {
				if recovered, err := s.store.Recover(s.now(), ids...); err == nil {
					for _, r := range recovered {
						s.logRecovery(r)
					}
				}
			}
		}
	}
}

// logRecovery is one line per decision, in the same words the record keeps:
// the outcome token, its reason, whether anything was signalled, and how long
// deciding took. Never a path, a command or an environment.
func (s *Service) logRecovery(r Recovered) {
	switch {
	case !r.Interrupted:
		s.logf("job %s: recovery %s (%s) in %s; left to the Companion running it", r.ID, r.Outcome, r.Reason, r.Duration)
	case r.Signalled:
		s.logf("job %s: recovery %s (%s) in %s; its abandoned programs were stopped, it is interrupted and is not run again",
			r.ID, r.Outcome, r.Reason, r.Duration)
	default:
		s.logf("job %s: recovery %s (%s) in %s; nothing was signalled, it is interrupted and is not run again",
			r.ID, r.Outcome, r.Reason, r.Duration)
	}
}

func (s *Service) worker() {
	defer s.workers.Done()
	for id := range s.queue {
		s.execute(id)
	}
}

// Submit accepts a job: validates the request against the profile, writes the
// record, and queues it.
//
// Everything that can be refused before a job exists is refused here — an
// unknown profile, an unknown action, an ungranted permission, options the
// action does not declare — so that a rejected request produces one clear error
// instead of a failed job the user has to open to find out why.
func (s *Service) Submit(request Request) (*Job, error) {
	j, err := s.admit(request)
	if err != nil {
		return nil, err
	}
	select {
	case s.queue <- j.ID:
	default:
		s.finish(j, Failed, "the job queue is full; wait for the running jobs to finish", nil)
		return nil, fmt.Errorf("job: the queue is full (%d waiting)", cap(s.queue))
	}
	s.logf("job %s queued: %s", j.ID, j.summarise())
	return j.Clone(), nil
}

// admit is everything Submit does short of queueing: the refusals, and the
// record. It is separate so that the one other way a job starts — a
// compatibility probe, run where it is needed rather than behind whatever the
// queue holds (compat.go) — is admitted by exactly the same code.
func (s *Service) admit(request Request) (*Job, error) {
	s.mu.Lock()
	closed, started := s.closed, s.started
	s.mu.Unlock()
	if closed {
		return nil, errors.New("job: the Companion is shutting down and is not accepting jobs")
	}
	if !started {
		// Without workers a submission would be recorded, queued, and never
		// looked at again — a job that sits in `queued` forever, which is a
		// worse answer than a refusal. Reading the store needs no workers, so
		// list, show, logs and cancel work on a service nobody started.
		return nil, errors.New("job: this job service was opened for reading only and cannot run anything")
	}

	entry, action, err := s.resolveAction(request)
	if err != nil {
		return nil, err
	}
	if err := s.authorize(entry, request); err != nil {
		return nil, err
	}

	now := s.now()
	id, err := NewID(now)
	if err != nil {
		return nil, err
	}
	// Resolved once here so a request that cannot become a command is refused
	// rather than queued. The result is thrown away: the job resolves again
	// when it runs, against its own staged inputs.
	invocation, err := s.resolve(id, request, entry, action, false)
	if err != nil {
		return nil, err
	}
	// The program the command names is asked what it is before a job exists,
	// when its profile requires something of it: an incompatible compiler is
	// refused here, with no record of a build that was never going to work.
	if err := s.ensureCompatible(entry, action, invocation.Command.Executable, request); err != nil {
		return nil, err
	}

	meta := entry.Profile.Metadata()
	j := &Job{
		SchemaVersion:  SchemaVersion,
		ID:             id,
		State:          Queued,
		Request:        request.clone(),
		ProfileID:      meta.ID,
		ProfileVersion: meta.Version,
		ProfileDigest:  entry.Digest,
		ProfileName:    meta.Name,
		ActionID:       action.ID,
		ActionTitle:    action.Title,
		Trust:          entry.Trust,
		SessionRole:    action.SessionRole,
		TimeoutSeconds: action.TimeoutSeconds,
		CreatedAt:      now,
		Owner:          Owner{PID: os.Getpid()},
		// Who admitted it, in which store, on which boot — so a recovery pass
		// can tell this process's queued job from a copy of it (NEW_326).
		Launch:  s.store.launch(id, ""),
		History: []Event{{State: Queued, At: now}},
	}
	if err := s.store.Save(j); err != nil {
		return nil, err
	}
	if err := s.store.Heartbeat(id, now); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.owned[id] = true
	if request.CorrelationID != "" {
		s.correlations[id] = request.CorrelationID
	}
	if request.FailureReportedBy != "" {
		s.failureOwners[id] = request.FailureReportedBy
	}
	s.mu.Unlock()
	return j, nil
}

// SubmitWatched is Submit with a writer that receives the program's output as
// it is produced.
//
// The writer is not persisted and is dropped when the job ends. It is how
// `companion job run --wait` shows a build happening rather than printing it
// afterwards, without a second execution path that streams.
func (s *Service) SubmitWatched(request Request, mirror io.Writer) (*Job, error) {
	j, err := s.Submit(request)
	if err != nil {
		return nil, err
	}
	if mirror != nil {
		s.mu.Lock()
		s.mirrors[j.ID] = mirror
		s.mu.Unlock()
	}
	return j, nil
}

// Preview resolves a request into the exact command it would run, and starts
// nothing.
//
// The workspace path it resolves against is the one a job with the returned id
// would get. That is what makes the preview honest: it is the same [Resolve]
// call, against the same layout, producing the same [profile.Command.Digest] as
// the run. Nothing is written to disk.
func (s *Service) Preview(request Request) (*Job, error) {
	entry, action, err := s.resolveAction(request)
	if err != nil {
		return nil, err
	}
	authErr := s.authorize(entry, request)

	now := s.now()
	id, err := NewID(now)
	if err != nil {
		return nil, err
	}
	invocation, err := s.resolve(id, request, entry, action, false)
	if err != nil {
		return nil, err
	}
	meta := entry.Profile.Metadata()
	j := &Job{
		SchemaVersion:  SchemaVersion,
		ID:             id,
		State:          Queued,
		Request:        request.clone(),
		ProfileID:      meta.ID,
		ProfileVersion: meta.Version,
		ProfileDigest:  entry.Digest,
		ProfileName:    meta.Name,
		ActionID:       action.ID,
		ActionTitle:    action.Title,
		Trust:          entry.Trust,
		SessionRole:    invocation.SessionRole,
		TimeoutSeconds: invocation.TimeoutSeconds,
		Workspace:      s.store.layout(id).Workspace,
		CreatedAt:      now,
		Command:        preview(invocation, s.store.layout(id), action, s.lookupEnv, s.redactor()),
		CustomArgs:     append([]string(nil), invocation.CustomArgs...),
	}
	if authErr != nil {
		// Shown rather than withheld. Reviewing what a profile would run is
		// exactly what somebody does *before* granting it anything, so a
		// preview that refused until the grant existed would have the order
		// backwards.
		j.Error = authErr.Error()
	}
	return j, nil
}

// Get returns one job.
func (s *Service) Get(id string) (*Job, error) {
	j, err := s.store.Load(id)
	if err != nil {
		return nil, err
	}
	return j.Clone(), nil
}

// List returns every job, newest first.
func (s *Service) List() ([]*Job, error) {
	jobs, err := s.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]*Job, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.Clone())
	}
	return out, nil
}

// Active is every job this process is supervising and has not finished,
// oldest first. It reads only the jobs this process owns — a handful — never
// the whole store, so the lifecycle can ask it every second.
func (s *Service) Active() []*Job {
	s.mu.Lock()
	ids := make([]string, 0, len(s.owned))
	for id := range s.owned {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	sort.Strings(ids)
	out := make([]*Job, 0, len(ids))
	for _, id := range ids {
		j, err := s.store.Load(id)
		if err != nil || j.State.Terminal() {
			continue
		}
		out = append(out, j.Clone())
	}
	return out
}

// Cancel asks a job to stop.
//
// It works whichever process is supervising the job: the request is a marker in
// the job's own directory, which the owning executor notices within a second.
// A job that has not started yet is stopped here and now, because there is no
// process to wait for.
func (s *Service) Cancel(id string) (*Job, error) {
	j, err := s.store.Load(id)
	if err != nil {
		return nil, err
	}
	if j.State.Terminal() {
		return nil, &TransitionError{JobID: id, From: j.State, To: Cancelling}
	}
	if err := s.store.RequestCancel(id); err != nil {
		return nil, err
	}
	if j.State == Queued {
		// Nothing has been resolved and nothing started. The worker will find
		// the marker before it does either, but recording it now means the
		// answer to "did that stop" does not depend on a queue this caller
		// cannot see.
		s.transition(j, Cancelling, "a stop was asked for before the job started")
		if err := s.store.Save(j); err != nil {
			return nil, err
		}
	}
	s.logf("job %s: stop requested", id)
	return j.Clone(), nil
}

// Retry runs a finished job's request again, as a new job.
//
// A new job, always. Re-running in place would destroy the record of what
// happened the first time, and for an [Interrupted] job — one whose outcome
// nobody knows — it would be the Companion deciding on its own that running the
// command a second time is safe. It is not this program's decision to make.
func (s *Service) Retry(id string) (*Job, error) {
	previous, err := s.store.Load(id)
	if err != nil {
		return nil, err
	}
	if !previous.Retryable() {
		return nil, fmt.Errorf("job: %s is %s; wait for it to finish, or cancel it, before running it again", id, previous.State)
	}
	request := previous.Request.clone()
	request.RetryOf = previous.ID
	return s.Submit(request)
}

// Logs returns one stream of a job's output.
//
// raw is the bytes the program wrote. Anything else is the user view: valid
// UTF-8, no terminal control sequences, credentials redacted. See redact.go for
// why both exist.
func (s *Service) Logs(id, stream string, raw bool) ([]byte, error) {
	name := stdoutLogName
	switch stream {
	case "", "stdout":
	case "stderr":
		name = stderrLogName
	default:
		return nil, fmt.Errorf("job: %q is not a stream; use stdout or stderr", stream)
	}
	data, err := s.store.ReadLog(id, name)
	if err != nil {
		return nil, err
	}
	if raw {
		return data, nil
	}
	return []byte(s.redactor().UserView(data)), nil
}

// Wait blocks until a job reaches a terminal state.
//
// It polls the record rather than waiting on an in-memory signal, so it works
// for a job another process is supervising — which is what `companion job run
// --wait` needs when the GUI server is the one running it.
func (s *Service) Wait(ctx context.Context, id string) (*Job, error) {
	for {
		j, err := s.store.Load(id)
		if err != nil {
			return nil, err
		}
		if j.State.Terminal() {
			return j.Clone(), nil
		}
		select {
		case <-ctx.Done():
			return j.Clone(), ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// redactor builds the current redactor from the caller's secret source.
func (s *Service) redactor() *Redactor {
	if s.secrets == nil {
		return NewRedactor()
	}
	return NewRedactor(s.secrets()...)
}

// resolveAction finds the profile and the action a request names.
func (s *Service) resolveAction(request Request) (CatalogEntry, profile.Action, error) {
	if strings.TrimSpace(request.ProfileID) == "" {
		return CatalogEntry{}, profile.Action{}, errors.New("job: the request names no profile")
	}
	if strings.TrimSpace(request.ActionID) == "" {
		return CatalogEntry{}, profile.Action{}, errors.New("job: the request names no action")
	}
	entry, err := s.catalog.Lookup(request.ProfileID)
	if err != nil {
		return CatalogEntry{}, profile.Action{}, err
	}
	// Validated on every submission, not only on import. A document on disk can
	// change after it was approved, and a profile that no longer validates is
	// one whose permissions summary is no longer the one the user read.
	if err := entry.Profile.Validate(); err != nil {
		return CatalogEntry{}, profile.Action{}, fmt.Errorf("job: %s is no longer a valid profile: %w", request.ProfileID, err)
	}
	action, found := entry.Profile.ActionByID(request.ActionID)
	if !found {
		ids := make([]string, 0)
		for _, candidate := range entry.Profile.ActionList() {
			ids = append(ids, candidate.ID)
		}
		sort.Strings(ids)
		return CatalogEntry{}, profile.Action{}, fmt.Errorf("job: %s has no action %q (it has: %s)",
			request.ProfileID, request.ActionID, strings.Join(ids, ", "))
	}
	return entry, action, nil
}

// authorize is the gate. A built-in profile passes because installing the build
// was the decision; anything else needs a grant recorded against the digest of
// the document as it is now.
func (s *Service) authorize(entry CatalogEntry, request Request) error {
	var grant *profile.Grant
	if local, found := s.binding(request.ProfileID); found {
		grant = local.Grant
	}
	return profile.Authorize(entry.Profile, entry.Trust, entry.Digest, grant)
}

func (s *Service) binding(profileID string) (binding.LocalBinding, bool) {
	if s.bindings == nil {
		return binding.LocalBinding{}, false
	}
	return s.bindings(profileID)
}

// roots merges the machine's roots for a profile: the binding's, then the
// request's overrides, then the job's own workspace.
//
// The workspace is last and cannot be overridden. It is created and destroyed
// by this package, and a request that could point it somewhere else could point
// it at the user's home directory.
func (s *Service) roots(id string, request Request) map[string]string {
	out := map[string]string{}
	if local, found := s.binding(request.ProfileID); found {
		for role, path := range local.Roots {
			out[role] = path
		}
	}
	for role, path := range request.Roots {
		if role == profile.RootWorkspace {
			continue
		}
		out[role] = path
	}
	out[profile.RootWorkspace] = s.store.layout(id).Workspace
	return out
}

// executables merges the binding's resolved executable paths with the request's
// overrides.
func (s *Service) executables(request Request) map[string]string {
	out := map[string]string{}
	if local, found := s.binding(request.ProfileID); found {
		for name, path := range local.Executables {
			out[name] = path
		}
	}
	for name, path := range request.Executables {
		out[name] = path
	}
	return out
}

// inputRoots is the set a staged input's source must come from.
//
// The job's declared roots, minus the workspace, which does not exist yet at
// staging time and holds nothing of the user's. Empty means unrestricted — see
// [plannedInput] for why that is the right answer on a machine with no
// bindings.
func (s *Service) inputRoots(id string, request Request) []string {
	roots := s.roots(id, request)
	out := make([]string, 0, len(roots))
	for _, role := range sortedKeys(roots) {
		if role == profile.RootWorkspace {
			continue
		}
		out = append(out, roots[role])
	}
	return out
}

// resolve turns a request into an exact invocation.
//
// stage decides whether the user's input files are actually copied. False is
// the preview and the submit-time check: the same paths are computed and the
// same errors are raised, without touching anything.
func (s *Service) resolve(id string, request Request, entry CatalogEntry, action profile.Action, stage bool) (profile.Invocation, error) {
	l := s.store.layout(id)
	allowed := s.inputRoots(id, request)
	groups := make(map[string]string, len(action.Inputs))
	for _, declared := range action.Inputs {
		groups[declared.Name] = declared.StageGroup()
	}
	inputRoles := make(map[string]string, len(action.Inputs))
	for _, declared := range action.Inputs {
		inputRoles[declared.Name] = declared.Role
	}
	inputs := make(map[string]string, len(request.Inputs))
	for _, name := range sortedKeys(request.Inputs) {
		resolved, destination, err := plannedInput(l, name, groups[name], request.Inputs[name], allowed)
		if err != nil {
			return profile.Invocation{}, err
		}
		if stage {
			if err := stageInput(name, resolved, destination); err != nil {
				return profile.Invocation{}, err
			}
			// Read as what its role says it is, before a process is started
			// on it: a `.srf` that is empty lights a map without a word, and
			// a `.prt` that is not one fails only after the stage began.
			if err := checkArtifact("input", name, inputRoles[name], destination); err != nil {
				return profile.Invocation{}, failure.As(failure.InputInvalid, err)
			}
		}
		inputs[name] = destination
	}

	hostEnv := map[string]string{}
	if action.Environment != nil {
		for _, name := range action.Environment.Inherit {
			if value, present := s.lookupEnv(name); present {
				hostEnv[name] = value
			}
		}
	}

	// A tool's own recorded tokens first (the older, per-tool form), then the
	// stage's: what a pipeline says about its own stage is the more specific.
	var extra []string
	if local, found := s.binding(request.ProfileID); found {
		extra = append(extra, local.Arguments[action.Executable]...)
	}
	extra = append(extra, request.StageArgs...)
	invocation, err := profile.Resolve(entry.Profile, action.ID, profile.Request{
		Platform:    profile.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Roots:       s.roots(id, request),
		Home:        l.Home,
		Executables: s.executables(request),
		Inputs:      inputs,
		Options:     request.Options,
		Runtime:     request.Runtime,
		HostEnv:     hostEnv,
		ExtraArgs:   extra,
	})
	if err != nil {
		return profile.Invocation{}, err
	}
	invocation.ProfileDigest = entry.Digest
	return invocation, nil
}

// execute is one job's whole life inside a worker.
func (s *Service) execute(id string) {
	j, err := s.store.Load(id)
	if err != nil {
		s.logf("job %s: %v", id, err)
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.mirrors, id)
		delete(s.owned, id)
		delete(s.live, id)
		sampling := s.samplers[id]
		delete(s.samplers, id)
		s.mu.Unlock()
		if sampling != nil {
			sampling.Stop()
		}
	}()

	if s.store.CancelRequested(id) {
		s.finish(j, Cancelled, "stopped before it started", nil)
		return
	}
	// A job still in the queue when the Companion started shutting down. It is
	// marked interrupted without being started: beginning a process here would
	// mean spawning something only to kill it a moment later, and telling the
	// user it "ran".
	if err := s.ctxOrBackground().Err(); err != nil {
		s.finish(j, Interrupted, "the Companion shut down before this job started", nil)
		return
	}
	if err := s.step(j, Resolving, ""); err != nil {
		s.logf("job %s: %v", id, err)
		return
	}

	l := s.store.layout(id)
	if err := l.create(); err != nil {
		s.finish(j, Failed, err.Error(), nil)
		return
	}
	j.Workspace = l.Workspace
	j.ArtifactDir = l.Artifacts

	entry, action, err := s.resolveAction(j.Request)
	if err != nil {
		s.fail(j, err)
		return
	}
	if err := s.authorize(entry, j.Request); err != nil {
		s.fail(j, err)
		return
	}
	// The digest is re-read here, not carried from submission: a document on
	// disk can change between the two, and running one the user approved the
	// other version of is exactly what the digest exists to prevent.
	if j.ProfileDigest != "" && entry.Digest != j.ProfileDigest {
		s.finish(j, Failed, fmt.Sprintf("job: %s changed on disk after this job was queued (%s, now %s)",
			j.ProfileID, j.ProfileDigest, entry.Digest), nil)
		return
	}

	invocation, err := s.resolve(id, j.Request, entry, action, true)
	if err != nil {
		s.fail(j, err)
		return
	}
	// Asked again, for the same reason the digest is re-read above: the file
	// at that path may not be the file that was there when this was queued.
	if err := s.ensureCompatible(entry, action, invocation.Command.Executable, j.Request); err != nil {
		s.fail(j, err)
		return
	}

	s.mu.Lock()
	mirror := s.mirrors[id]
	s.mu.Unlock()

	j.SidecarLogs = sidecarLogs(action, invocation)
	j.CustomArgs = append([]string(nil), invocation.CustomArgs...)

	progress := newProgressTracker(time.Now)
	// A tool, not an engine: an engine is a game somebody is playing, and its
	// CPU and memory are not a build's (NEW_365).
	measure := action.SessionRole == ""
	run := &execution{
		progress:         progress,
		id:               id,
		layout:           l,
		invocation:       invocation,
		action:           action,
		store:            s.store,
		redactor:         s.redactor(),
		mirror:           mirror,
		lookupEnv:        s.lookupEnv,
		maxTimeout:       s.maxTimeout,
		toolTimeout:      s.toolTimeout,
		verify:           s.verifyProgram,
		commandLineLimit: commandLineLimit(entry.Profile),
		onStarted: func(pid int, command *CommandPreview) error {
			j.Command = command
			j.Owner = Owner{PID: os.Getpid()}
			// The child and the launch are recorded together, in one save: a
			// record never names a running process without also naming the
			// store and supervisor that started it. A retry is a new job, so
			// it is launched — and owned — afresh, never inherited.
			j.Process = ProcessIdentity{PID: pid, StartTicks: processStartTicks(pid)}
			j.Launch = s.store.launch(id, invocation.Command.WorkingDir)
			j.StartedAt = s.now()
			j.TimeoutSeconds = invocation.TimeoutSeconds
			// The sampler is registered BEFORE Running is published, so a
			// job a reader sees as Running always has a resource reading to
			// give (AUCOM #30): a Live call in the window between the two
			// used to answer with no Resources at all. A tool whose tree
			// cannot be read still registers a sampler, one that says why it
			// is unavailable, so "no reading" never means "not looked yet".
			var sampling *sampler
			if measure {
				sampling = startSampler(pid, j.Process.StartTicks, time.Now)
				if s.beforeSamplerRegistered != nil {
					s.beforeSamplerRegistered(id)
				}
				s.mu.Lock()
				s.samplers[id] = sampling
				s.mu.Unlock()
			}
			if err := s.step(j, Running, fmt.Sprintf("pid %d", pid)); err != nil {
				// Running was not recorded, so the executor stops the
				// process and nothing will read it: the sampler goes with it,
				// and the record keeps no summary of a run it never began.
				if sampling != nil {
					s.mu.Lock()
					delete(s.samplers, id)
					s.mu.Unlock()
					sampling.Stop()
				}
				return err
			}
			return nil
		},
		onCaptures: func(stdout, stderr *capture) {
			s.mu.Lock()
			s.live[id] = &liveCaptures{stdout: stdout, stderr: stderr, progress: progress}
			s.mu.Unlock()
		},
	}
	result := run.run(s.ctxOrBackground())

	// The process tree has been reaped: its readings end here, whether it
	// exited, timed out, was stopped or the Companion is shutting down, and the
	// peaks are what the record keeps.
	s.mu.Lock()
	sampling := s.samplers[id]
	s.mu.Unlock()
	if sampling != nil {
		j.Resources = sampling.Stop().summary()
	}

	if j.Command == nil {
		j.Command = result.command
	}
	j.Stdout = result.stdout
	j.Stderr = result.stderr
	j.Diagnostics = result.diagnostics
	j.ExitCode = result.exitCode
	j.TimedOut = result.reason == stopTimedOut

	// Outputs are collected whatever the outcome. A failed compile still wrote
	// a point file, and that is the thing a user needs to find the leak.
	roles := map[string]string{}
	optional := map[string]bool{}
	plans := map[string]outputPlan{}
	for _, output := range action.Outputs {
		roles[output.Name] = output.Role
		optional[output.Name] = output.Optional
		plans[output.Name] = outputPlan{Home: output.OutputBase() == profile.BaseHome, Glob: output.Glob}
	}
	artifacts, collectErr := collect(l, invocation.Outputs, roles, optional, plans)
	j.Artifacts = artifacts
	if collectErr != nil {
		// A required output that is not there. When the program said why — a
		// leak, in its own classified line — that is the class; otherwise the
		// absence is all that is known.
		collectErr = failure.As(firstNonEmpty(errorClass(result.diagnostics), failure.OutputMissing), collectErr)
	}

	switch {
	case result.reason == stopShutdown:
		s.finish(j, Interrupted, "the Companion shut down while this job was running", nil)
		return
	case result.reason == stopCancelled || s.store.CancelRequested(id):
		// A started job reaches Cancelled through Cancelling, as the state
		// machine says. Going straight there was a transition finish() had to
		// force, and it logged the violation on every Stop.
		if j.State == Running || j.State == Resolving {
			if err := s.step(j, Cancelling, "a stop was asked for while it was running"); err != nil {
				s.logf("job %s: %v", id, err)
			}
		}
		s.finish(j, Cancelled, "stopped because you asked", nil)
		return
	case result.err != nil && result.exitCode != nil && cleanStopProof(action, result.diagnostics) != "":
		// The program printed the line its profile says only a normal quit
		// prints, then exited non-zero: a quit that crashed on the way out.
		// Recorded as a stop, with the exit status and the line kept as the
		// evidence, so a hosted game ends `host_stopped` and not `host_crashed`.
		s.finish(j, Succeeded, fmt.Sprintf("clean stop: exited with status %d after %q (%s)",
			*result.exitCode, cleanStopProof(action, result.diagnostics), result.err.Error()), nil)
		return
	case result.err != nil:
		// A failure status says the program failed. When the program also said
		// WHY, in a line its profile classes — ioquake3's "Quake 3 data files
		// are missing" — that is the kind of failure this was: the status is
		// kept in the sentence, and the class is the program's own word.
		if failure.Of(result.err) == failure.ToolFailed {
			if said := errorClass(result.diagnostics); said != "" {
				j.FailureClass = said
				s.finish(j, Failed, result.err.Error(), nil)
				return
			}
		}
		s.fail(j, result.err)
		return
	}
	// The process exited with a success status. Three things can still make
	// its result unusable, and exit status alone says none of them (Q3_010):
	// a line the profile marks `fatal`, a required output that is absent, and
	// an output that exists and is not what its role says.
	if fatal := fatalDiagnostic(result.diagnostics); fatal != nil {
		s.fail(j, failure.As(firstNonEmpty(fatal.Class, failure.FatalDiagnostic), fmt.Errorf(
			"job: %s exited 0 after printing a line its profile marks fatal (%s): %s",
			filepath.Base(invocation.Command.Executable), fatal.RuleID, fatal.Raw)))
		return
	}
	if collectErr != nil {
		s.fail(j, collectErr)
		return
	}
	for _, artifact := range artifacts {
		if artifact.Missing {
			continue
		}
		if err := checkArtifact("output", artifact.Name, artifact.Role, artifact.Path); err != nil {
			s.fail(j, failure.As(failure.OutputInvalid, err))
			return
		}
	}
	s.finish(j, Succeeded, "", func() {
		if !s.keep {
			// The workspace goes; the artifacts and the logs stay. Nothing here
			// can reach a file the user owns: inputs were copied in, outputs
			// were copied out.
			if err := l.remove(); err != nil {
				s.logf("job %s: %v", id, err)
			}
		}
	})
}

// fail finishes a job as Failed, recording what kind of failure it was when the
// error says.
func (s *Service) fail(j *Job, err error) {
	j.FailureClass = failure.Of(err)
	s.finish(j, Failed, err.Error(), nil)
}

// checkArtifact reads a staged input or a collected output as its role.
//
// An [artifactcheck.Invalid] becomes the job's failure. A file that could not
// be read at all is reported the same way and says so: an output the Companion
// just copied and cannot open is not a result either.
func checkArtifact(kind, name, role, path string) error {
	err := artifactcheck.Check(role, path)
	switch {
	case err == nil:
		return nil
	case artifactcheck.IsInvalid(err):
		return fmt.Errorf("job: the %s %q is %w", kind, name, err)
	}
	return fmt.Errorf("job: the %s %q could not be read as %s: %w", kind, name, role, err)
}

// fatalDiagnostic is the first finding whose rule is marked `fatal`.
func fatalDiagnostic(diagnostics []Diagnostic) *Diagnostic {
	for i := range diagnostics {
		if diagnostics[i].Fatal {
			return &diagnostics[i]
		}
	}
	return nil
}

// errorClass is the class of the first error-severity finding that has one.
func errorClass(diagnostics []Diagnostic) string {
	for _, d := range diagnostics {
		if d.Severity == profile.SeverityError && d.Class != "" {
			return d.Class
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (s *Service) ctxOrBackground() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

// step moves a job to a new state and persists it.
func (s *Service) step(j *Job, to State, note string) error {
	if err := Transition(j.ID, j.State, to); err != nil {
		return err
	}
	s.transition(j, to, note)
	return s.store.Save(j)
}

func (s *Service) transition(j *Job, to State, note string) {
	j.State = to
	j.History = append(j.History, Event{State: to, At: s.now(), Note: note})
}

// sidecarLogs is the transcripts an action declares, where this job's tool
// will write them.
//
// A declared output is a transcript when its artifact role says it is a log —
// the `.log` suffix every built-in toolchain profile uses (`q1.compile.log`,
// `q1.vis.log`) — or when the file it names is a `.log`. Which files those are
// is the document's statement; nothing here goes looking in the workspace for
// files nobody declared.
func sidecarLogs(action profile.Action, invocation profile.Invocation) []SidecarLog {
	var out []SidecarLog
	for _, output := range action.Outputs {
		path, resolved := invocation.Outputs[output.Name]
		if !resolved || path == "" {
			continue
		}
		if !strings.HasSuffix(output.Role, ".log") && !strings.EqualFold(filepath.Ext(path), ".log") {
			continue
		}
		out = append(out, SidecarLog{Name: output.Name, Title: output.Title, Path: path})
	}
	return out
}

// cleanStopProof returns the raw line of the first diagnostic whose rule the
// action marks `clean_stop`, or "" when the program printed none. Only the
// program's own words decide it; the exit status alone never does.
func cleanStopProof(action profile.Action, diagnostics []Diagnostic) string {
	for _, rule := range action.Diagnostics {
		if !rule.CleanStop {
			continue
		}
		for _, d := range diagnostics {
			if d.RuleID == rule.ID {
				return d.Raw
			}
		}
	}

	return ""
}

// finish records a terminal state. It is the only way a job stops.
func (s *Service) finish(j *Job, state State, message string, after func()) {
	if j.State.Terminal() {
		return
	}
	if err := Transition(j.ID, j.State, state); err != nil {
		// A state machine violation is a bug in this file, not something a user
		// can act on. It is recorded on the job rather than swallowed, so the
		// evidence survives.
		s.logf("job %s: %v", j.ID, err)
		j.History = append(j.History, Event{State: state, At: s.now(), Note: "forced: " + err.Error()})
		j.State = state
	} else {
		s.transition(j, state, message)
	}
	if state != Succeeded && message != "" {
		j.Error = s.redactor().Redact(message)
	}
	j.FinishedAt = s.now()
	j.Owner = Owner{}
	if err := s.store.Save(j); err != nil {
		s.logf("job %s: %v", j.ID, err)
	}
	_ = s.store.ClearCancel(j.ID)
	if after != nil {
		after()
	}
	s.logf("job %s %s", j.ID, state)
	s.mu.Lock()
	correlation := s.correlations[j.ID]
	delete(s.correlations, j.ID)
	reportedBy := s.failureOwners[j.ID]
	delete(s.failureOwners, j.ID)
	s.mu.Unlock()
	if s.onFinished != nil {
		finished := j.Clone()
		finished.Request.FailureReportedBy = reportedBy
		s.onFinished(finished, correlation)
	}
}

// verifierFor is the check run before a program is started or its answer
// believed: Options.ProgramEvidence when given, else Options.VerifyProgram,
// else none.
func verifierFor(options Options) func(string) (*ProgramEvidence, error) {
	switch {
	case options.ProgramEvidence != nil:
		return func(path string) (*ProgramEvidence, error) {
			evidence, err := options.ProgramEvidence(path)
			if err != nil {
				return nil, err
			}
			return &evidence, nil
		}
	case options.VerifyProgram != nil:
		return func(path string) (*ProgramEvidence, error) { return nil, options.VerifyProgram(path) }
	}
	return nil
}
