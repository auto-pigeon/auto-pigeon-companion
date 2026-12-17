package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/assetref"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/assetsync"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/aub"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/build"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/converter"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/job"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakadapter"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakintent"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/maturity"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/q3packages"
)

// The Build area: several supervised jobs, wired, with a manifest.
//
// # A build outlives its HTTP request, and its record outlives the process
//
// A compile takes minutes. Nothing here holds a request open for one: the POST
// returns as soon as the build has an identity, and everything after that is
// read from the manifest on disk. That is not an optimisation, it is what makes
// the page reloadable — a user who closes the tab, or restarts the Companion,
// comes back to a build list that is exactly as complete as it was, because the
// manifest was never in memory to lose.
//
// [buildRuns] holds only what genuinely cannot be on disk: the log stream while
// it is being produced, and the fact that THIS process is the one running it.
//
// # Cancelling stops the step, not the bookkeeping
//
// A build is cancelled by cancelling the job its current step is, through the
// same [job.Service] a `companion job cancel` uses — so the process tree is
// signalled the way the executor signals one, the step records that it was
// cancelled, and the manifest is completed rather than abandoned. Cancelling the
// build's context instead would leave a compiler running with nothing waiting
// for it.

// buildRuns is what this process knows about builds it is running.
type buildRuns struct {
	mu   sync.Mutex
	runs map[string]*buildRun
	// starting is every build request being started or running, by its
	// identity (buildRequestKey): two presses or two tabs asking for the same
	// build start it once (NEW_365).
	starting map[string]*buildClaim
	// observed is called after each thing a read of a build looked at — the
	// run's own completion, the manifest on disk — with the build it was about,
	// or "" for the whole list. Nil outside a test: it is the one place a test
	// can finish a build BETWEEN two of a response's observations, which is the
	// interleaving NEW_323B was about and which no amount of waiting produces
	// on demand.
	observed func(id string)
	// passed is nil outside a test. It is told when a build's goroutine reaches
	// a point of its ending ("returned": the runner has returned and the run is
	// not recorded as over; "exited": nothing of it is left), which is how a
	// test holds the two windows a read and a claim could disagree in (NEW_371D).
	passed func(id, point string)
}

func (r *buildRuns) observe(id string) {
	if r.observed != nil {
		r.observed(id)
	}
}

func (r *buildRuns) pass(id, point string) {
	if r.passed != nil {
		r.passed(id, point)
	}
}

func newBuildRuns() *buildRuns {
	return &buildRuns{runs: map[string]*buildRun{}, starting: map[string]*buildClaim{}}
}

// buildClaim is one start's hold on a build request, and the pointer is what
// owns it: a build has no id when it claims, and a key outlives any one build.
// Everything done with a claim is done with the claim that was granted, so a
// build that has been replaced can neither free nor rename what replaced it
// (NEW_371D).
type buildClaim struct {
	key string
	// id is the build it became, "" until it has one. Under buildRuns.mu.
	id string
}

// claim reserves a build request, or returns the claim already holding it.
func (r *buildRuns) claim(key string) (mine, holder *buildClaim) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if held, busy := r.starting[key]; busy {
		return nil, held
	}
	mine = &buildClaim{key: key}
	r.starting[key] = mine
	return mine, nil
}

// named records the build a claim became.
func (r *buildRuns) named(claim *buildClaim, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	claim.id = id
}

// idOf is the build a claim became, "" while it has no id.
func (r *buildRuns) idOf(claim *buildClaim) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return claim.id
}

// release gives up a claim, if it is still the one holding its key. Safe to
// call twice, and late.
func (r *buildRuns) release(claim *buildClaim) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.starting[claim.key] == claim {
		delete(r.starting, claim.key)
	}
}

// claimBuild reserves a build request, or says which build holds it ("" while
// that one has no id yet).
//
// THE INVARIANT (NEW_371D): a request is refused only while a read of the
// build holding it would still say that build is live. The holder's own
// goroutine releases its claim when the run is recorded as over, which is not
// when a read learns that: the runner writes the terminal manifest a moment
// earlier (answerBuild), and a page that reads it and presses again is asking
// for a build nothing is doing. So a refusal first asks what a read would ask.
// A holder that has ended is replaced, by its own claim, so this cannot free a
// newer one; what it leaves behind is a goroutine with no more use for the
// request — the build's directory is its own.
func (s *Server) claimBuild(key string) (*buildClaim, string) {
	for {
		mine, holder := s.builds.claim(key)
		if mine != nil {
			return mine, ""
		}
		id := s.builds.idOf(holder)
		if id == "" || !s.buildHasEnded(id) {
			return nil, id
		}
		s.builds.release(holder)
	}
}

// buildHasEnded answers what answerBuild answers about a build this process
// started: over when the run is recorded as over, or when the manifest on disk
// says so. A manifest that cannot be read is not a reason to start a second
// copy of a build.
func (s *Server) buildHasEnded(id string) bool {
	run, tracked := s.builds.get(id)
	if !tracked {
		return false
	}
	if finished, _ := run.state(); finished {
		return true
	}
	dir, err := s.buildsDir()
	if err != nil {
		return false
	}
	manifest, err := build.Find(dir, id)
	return err == nil && manifest.State.Terminal()
}

// buildRequestKey is what makes two file-build requests the same build:
// everything they ask for but the label.
func buildRequestKey(request buildRequestBody) string {
	request.Label = ""
	raw, err := json.Marshal(request)
	if err != nil {
		return ""
	}
	return string(raw)
}

// buildRun is one build this process started.
type buildRun struct {
	// ID is empty until the runner has created the build directory. See
	// [build.Options.Announce].
	ID        string
	Label     string
	Pipeline  string
	StartedAt time.Time

	// log is the bounded live output. Bounded because a compiler can emit
	// hundreds of megabytes and a page that was streaming one must not become
	// the reason the machine runs out of memory.
	log *tailBuffer

	// cancel stops the run's context. It is for shutdown; cancelling a build
	// the user asked to stop goes through the executor. See the file comment.
	cancel context.CancelFunc

	// What finish recorded, all of it under mu and all of it at once: that the
	// run is over, what it ended with, and the manifest it ended on. Three
	// separate facts read at three separate moments is what NEW_323B repaired.
	mu   sync.Mutex
	done bool
	err  string
	// final is this process's own copy of the manifest the run ended on, and
	// nothing writes to it after finish: not the runner, which never sees this
	// pointer, and not a reader, which is why reconcileBuild is never handed
	// it. Nil until the run is over.
	final *build.Manifest
}

func (r *buildRuns) put(run *buildRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs[run.ID] = run
}

func (r *buildRuns) get(id string) (*buildRun, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[id]
	return run, ok
}

// active is every build this process is still running, newest first.
func (r *buildRuns) active() []*buildRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*buildRun, 0, len(r.runs))
	for _, run := range r.runs {
		run.mu.Lock()
		finished := run.done
		run.mu.Unlock()
		if !finished {
			out = append(out, run)
		}
	}
	return out
}

// finish records that the run is over, with the manifest it ended on.
//
// Called once, by the goroutine that ran the build, after the runner has
// returned — which is after it published the outputs and wrote the terminal
// manifest, or failed to and said so. The manifest is copied through its own
// encoding rather than kept: the runner's document has slices and maps a
// pointer would share, and the copy is exactly the document a read of the file
// would decode, including when the file could not be written.
func (r *buildRun) finish(manifest *build.Manifest, err error) {
	final := frozenManifest(manifest)
	if final != nil && !final.State.Terminal() {
		// The runner returns a finished manifest or none. One that still says
		// it is running would be answered as a build nothing is doing.
		final.State = job.Failed
		if final.Error == "" && err != nil {
			final.Error = err.Error()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done, r.final = true, final
	if err != nil {
		r.err = err.Error()
	}
}

func frozenManifest(manifest *build.Manifest) *build.Manifest {
	if manifest == nil {
		return nil
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return nil
	}
	var copied build.Manifest
	if json.Unmarshal(encoded, &copied) != nil {
		return nil
	}
	return &copied
}

func (r *buildRun) state() (finished bool, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done, r.err
}

// completion is the three facts finish recorded, read together.
func (r *buildRun) completion() (finished bool, message string, final *build.Manifest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done, r.err, r.final
}

// buildAnswer is what one read says about one build: the manifest, whether
// this process is still running it, and what it ended with.
type buildAnswer struct {
	manifest *build.Manifest
	live     bool
	message  string
	// run is the run this process has for the build, nil for a build it did
	// not start.
	run *buildRun
}

// answerBuild decides what a read says about a build, given the manifest that
// read found on disk.
//
// THE INVARIANT (NEW_323B): `live` and the manifest in one answer describe the
// same moment. An answer that is not live carries the manifest the build ended
// on; it never carries one from while it ran.
//
//   - A run this process has recorded as over is answered with the manifest it
//     ended on (buildRun.final), whatever the caller read from disk — that
//     read may be from before the run ended, which is the interleaving that
//     paired `live: false` with a `running` manifest and failed a release.
//   - A run this process has not recorded as over is live exactly while the
//     manifest read from disk is not terminal. The runner writes the terminal
//     manifest a moment before the run is recorded as over; a read in that
//     moment has the final document in its hands and says so.
//   - A build this process did not start is not live, and a manifest it left
//     `running` is reconciled: that is a stopped Companion's build, and the
//     only case reconciliation is for. A run of this process is never
//     reconciled — taking one for abandoned wrote `interrupted` over a manifest
//     that said `succeeded`.
//
// Nothing here waits, and nothing here is read under the registry's lock.
func (s *Server) answerBuild(persisted *build.Manifest) buildAnswer {
	run, tracked := s.builds.get(persisted.BuildID)
	s.builds.observe(persisted.BuildID)
	if !tracked {
		s.reconcileBuild(persisted)
		return buildAnswer{manifest: persisted}
	}
	finished, message, final := run.completion()
	switch {
	case finished && final != nil:
		return buildAnswer{manifest: final, message: message, run: run}
	case finished:
		// Over, with no manifest of its own to show. The file is the record.
		return buildAnswer{manifest: persisted, message: message, run: run}
	case persisted.State.Terminal():
		return buildAnswer{manifest: persisted, message: persisted.Error, run: run}
	}
	return buildAnswer{manifest: persisted, live: true, run: run}
}

// tailBuffer keeps the last bytes of a stream and counts what fell off.
//
// The last, not the first: a build's live view is being watched by somebody
// waiting for it to finish, and what they are waiting to see is the end. The
// whole output is not lost — it is in each step's own job log, which is
// captured with a head and a tail by internal/job and is what the manifest
// points at.
type tailBuffer struct {
	mu      sync.Mutex
	data    []byte
	dropped int64
	limit   int
}

func newTailBuffer(limit int) *tailBuffer { return &tailBuffer{limit: limit} }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if extra := len(b.data) - b.limit; extra > 0 {
		b.data = b.data[extra:]
		b.dropped += int64(extra)
	}
	return len(p), nil
}

func (b *tailBuffer) String() (string, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data), b.dropped
}

// liveLogBytes is how much of a running build's output the page can see.
const liveLogBytes = 128 << 10

func (s *Server) buildAPI() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/v1/build/pipelines":               s.handleBuildPipelines,
		"POST /api/v1/build/preview":                s.handleBuildPreview,
		"GET /api/v1/build/runs":                    s.handleBuildList,
		"GET /api/v1/build/latest":                  s.handleBuildLatest,
		"POST /api/v1/build/runs":                   s.handleBuildStart,
		"GET /api/v1/build/runs/{id}":               s.handleBuildGet,
		"POST /api/v1/build/runs/{id}/cancel":       s.handleBuildCancel,
		"GET /api/v1/build/runs/{id}/output/{name}": s.handleBuildOutput,
	}
}

// buildRunner builds a [build.Runner] against this run's directories.
func (s *Server) buildRunner(announce func(*build.Manifest)) (*build.Runner, error) {
	service, err := s.requireJobsService()
	if err != nil {
		return nil, err
	}
	dir, err := s.buildsDir()
	if err != nil {
		return nil, err
	}
	bindingsPath, err := s.bindingsPath()
	if err != nil {
		return nil, err
	}
	registry, err := s.toolRegistry()
	if err != nil {
		return nil, err
	}
	if s.bundleUseErr != nil {
		return nil, s.bundleUseErr
	}
	return build.New(build.Options{
		Service:   service,
		Dir:       dir,
		Bindings:  binding.Lookup(bindingsPath),
		Companion: s.version,
		Announce:  announce,
		Hold:      s.toolGate.hold,
		Lease:     ToolLeaser(registry, s.bundleUse, "companion serve "+s.version, leaseWait),
		// A map from Auto-Pigeon is compiled as the copy the bundled converter
		// checks and writes (internal/build mapconfine.go, NEW_434).
		CanonicalMap: func(ctx context.Context, source, destination string) ([]string, error) {
			return converter.CanonicalMap(ctx, s.runner, source, destination)
		},
		PointEntities: func(ctx context.Context, path string) (int, error) {
			return converter.PointEntities(ctx, s.runner, path)
		},
	})
}

// reconcileBuild records a build a stopped Companion left `running`; see
// build.Reconcile. Only for a build this process is not running itself.
func (s *Server) reconcileBuild(manifest *build.Manifest) {
	if s.jobs == nil || manifest.Directory == "" {
		return
	}
	if build.Reconcile(manifest, s.jobs.Get, time.Now()) {
		// A manifest that cannot be rewritten is still answered reconciled;
		// the next read tries the write again.
		_ = manifest.Save(manifest.Directory)
	}
}

func (s *Server) requireJobsService() (*job.Service, error) {
	if s.jobs == nil {
		return nil, errors.New("this build has no job service")
	}
	return s.jobs, nil
}

// handleBuildPipelines lists what can be built, and says what is missing when
// something cannot be.
//
// `runnable` is not a guess: it is the same capability index the runner itself
// resolves with, so a pipeline listed as ready is one whose every step has a
// provider on this machine.
func (s *Server) handleBuildPipelines(w http.ResponseWriter, r *http.Request) {
	runner, err := s.buildRunner(nil)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	catalog, err := s.catalog()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	entries, err := catalog.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	set, _, err := s.bindings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	engines, err := s.engineEntries()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	items := make([]map[string]any, 0)
	for _, entry := range entries {
		pipeline, isPipeline := entry.Profile.(*profile.PipelineProfile)
		if !isPipeline {
			continue
		}
		meta := entry.Profile.Metadata()
		steps := make([]map[string]any, 0, len(pipeline.Steps))
		missing := make([]string, 0)
		runnable := true
		for _, step := range pipeline.Steps {
			row := map[string]any{
				"id": step.ID, "title": step.Title, "capability": step.Capability,
			}
			tool, action, provided := runner.Resolver().ProviderForStep(step)
			if provided {
				toolMeta := tool.Metadata()
				row["provider"] = map[string]any{
					"id": toolMeta.ID, "name": toolMeta.Name,
					"version": toolMeta.Version, "action": action.ID,
				}
				if toolEntry, ok := runner.Resolver().EntryForStep(step); ok {
					local, _ := set.Find(toolMeta.ID)
					row["provider_trust"] = toolEntry.Trust
					row["provider_authorized"] = profile.Authorize(
						toolEntry.Profile, toolEntry.Trust, toolEntry.Digest, local.Grant) == nil
					row["provider_version"] = local.ResolvedVersion
					row["provider_bound"] = local.ProfileID != ""
				}
			} else {
				missing = append(missing, step.Capability)
				runnable = false
			}
			steps = append(steps, row)
		}
		family := documentFamily(pipeline)
		items = append(items, map[string]any{
			"id": meta.ID, "name": meta.Name, "summary": meta.Summary,
			"version": meta.Version, "trust": entry.Trust, "digest": entry.Digest,
			"inputs": inputPayload(pipeline.Inputs, family), "outputs": pipeline.Outputs,
			"steps": steps, "missing_capabilities": missing, "runnable": runnable,
			"engine_family": family, "maturity": describeMaturity(family),
			"readiness": pipelineReadiness(pipeline, runner.Resolver(), set).view(),
			// Which engines can play what this build makes, on the documents'
			// own word (engineFits) — the page's only source for it.
			"engine_fit": engineFitView(family, engines),
		})
		// A leak test is a question about a map, not a build of it. The page
		// asks this flag rather than knowing a pipeline id (`Q3_018`).
		if s.isLeakPipeline(meta.ID) {
			items[len(items)-1]["leak_test"] = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// inputPayload is a pipeline's declared inputs, each carrying the source kind
// the Build page should ask for.
//
// The classification is done HERE and not in the browser: which artifact role is
// a map source, and which representation a given engine family uses for its
// textures, is schema knowledge, and a second copy of it in JavaScript is a copy
// that would eventually disagree. The page renders what this says
// (AUCOM/AUT 246I). Every existing field is passed through unchanged, so this is
// an additive payload change and an older page ignores `source_kind`.
func inputPayload(inputs []profile.InputSpec, family string) []map[string]any {
	rows := make([]map[string]any, 0, len(inputs))
	for _, input := range inputs {
		rows = append(rows, map[string]any{
			"name":        input.Name,
			"title":       input.Title,
			"role":        input.Role,
			"required":    input.Required,
			"extensions":  input.Extensions,
			"stage_with":  input.StageWith,
			"source_kind": profile.InputSourceKind(input.Role, family),
		})
	}
	return rows
}

// buildRequestBody is what the Build area sends.
type buildRequestBody struct {
	Pipeline string `json:"pipeline"`
	// Inputs maps a declared pipeline input to a path on this machine, or to an
	// `aub:<type>/<id>@<revision>` reference — see internal/assetref. Each one
	// is a FILE.
	Inputs map[string]string `json:"inputs,omitempty"`
	// Roots maps a root role to a DIRECTORY on this machine, for this build
	// only — `content_root` is the texture folder EricW's `qbsp` is given with
	// `-wadpath`. Additive: a page that sends none behaves exactly as before.
	//
	// `AUCOM/AUT 246I` classified the Quake 1 texture input as a folder in the
	// page and in internal/profile and left this request model alone, so the
	// folder the user chose went through `checkOpenFile` and was rejected as
	// "not a file". This field is the other half of that fix.
	Roots         map[string]string            `json:"roots,omitempty"`
	Options       map[string]map[string]string `json:"options,omitempty"`
	Label         string                       `json:"label,omitempty"`
	Strict        bool                         `json:"strict,omitempty"`
	LeakRequestID string                       `json:"leak_request_id,omitempty"`
}

// resolveRoots checks each supplied root as a DIRECTORY.
//
// Checked here, by name, for the reason the inputs are: a message that says
// which root was wrong is one the user can act on, and the alternative is a
// failure from inside the build naming a path and not a field.
//
// What it does NOT do is invent provenance. A directory a user chose is a
// directory a user chose; the Build & Run coordinator, which holds a verified
// bundle, records the bundle itself.
func (s *Server) resolveRoots(request buildRequestBody) (
	map[string]string, map[string]build.RootSource, error) {
	if len(request.Roots) == 0 {
		return nil, nil, nil
	}
	roots := make(map[string]string, len(request.Roots))
	sources := make(map[string]build.RootSource, len(request.Roots))
	for role, value := range request.Roots {
		path, err := checkDirectory(value)
		if err != nil {
			return nil, nil, fmt.Errorf("the %q folder: %w", role, err)
		}
		roots[role] = path
		sources[role] = build.RootSource{Kind: build.RootFromLocalDirectory}
	}

	return roots, sources, nil
}

// resolveInputs turns the request's inputs into files, fetching from AUB where
// an input names an asset.
//
// The staging directory is inside the builds directory and per-request, so two
// builds started at once cannot write over each other's copy of a map.
//
// That directory has exactly one owner: the call that made it (issue #12). On
// every error this removes it before returning; on success it hands the owner
// back as release, which removes that one directory, is safe to call more than
// once, and does nothing when the request needed no stage. The runner copies
// what it needs out of the stage and keeps the conversion manifest in the build
// (internal/build keepConversionManifest), so after that the stage is a second
// copy nobody reads.
func (s *Server) resolveInputs(ctx context.Context, request buildRequestBody) (
	map[string]string, map[string]build.SourceRef, map[string]build.Conversion, *build.BoundPackages, func(), error) {
	var stage string
	inputs, sources, conversions, packages, err := s.resolveInputsInto(ctx, request, &stage)
	if err != nil {
		removeStage(stage)
		return nil, nil, nil, nil, func() {}, err
	}
	var once sync.Once
	return inputs, sources, conversions, packages, func() { once.Do(func() { removeStage(stage) }) }, nil
}

// removeStage removes one conversion stage. "" is a request that made none, and a
// stage already gone is not an error: the removal's whole job is that it is gone.
func removeStage(stage string) {
	if stage != "" {
		_ = os.RemoveAll(stage)
	}
}

// resolveInputsInto is resolveInputs without the ownership: it records the
// stage it makes in *owned, as soon as it exists, and leaves removing it to
// the caller.
func (s *Server) resolveInputsInto(ctx context.Context, request buildRequestBody, owned *string) (
	map[string]string, map[string]build.SourceRef, map[string]build.Conversion, *build.BoundPackages, error) {
	anyRef := false
	for _, value := range request.Inputs {
		if assetref.Is(value) {
			anyRef = true
			break
		}
	}
	resolved := make(map[string]string, len(request.Inputs))
	var sources map[string]build.SourceRef
	if !anyRef {
		// Local files only. Each is checked here rather than left to fail
		// somewhere inside the build, so the message names the input.
		for name, value := range request.Inputs {
			path, err := checkOpenFile(value)
			if err != nil {
				return nil, nil, nil, nil, fmt.Errorf("the input %q: %w", name, err)
			}
			resolved[name] = path
		}
		if !assetref.HasLocalAPMap(resolved) {
			return resolved, nil, nil, nil, nil
		}
	}

	buildsDir, err := s.buildsDir()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	stage, err := os.MkdirTemp(ensureDir(buildsDir), "inputs-")
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("creating a staging directory: %w", err)
	}
	*owned = stage
	local := resolved
	if anyRef {
		store, err := s.assets()
		if err != nil {
			return nil, nil, nil, nil, err
		}
		// The syncer is optional on purpose: a pinned revision already in the cache
		// builds with no session and no network. Only `current`, and a revision
		// this machine has never fetched, need one.
		var syncer *assetsync.Syncer
		if client := s.aubClient(); client != nil && client.Authenticated() {
			if made, err := assetsync.NewSyncer(ctx, client, store); err == nil {
				syncer = made
			}
		}
		resolved, sources, err = assetref.ResolveAll(ctx, store, syncer, request.Inputs, stage)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		local = request.Inputs
	}
	// A local `.apmap` is converted from a copy in the stage, never beside the
	// user's own file. Before Q3_010 only the terminal did this; the page sent
	// the APMap to the compiler as it was.
	resolved, err = assetref.StageLocalAPMaps(local, resolved, stage)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// The packages the saved map is bound to, by digest, through the Companion's
	// own session: the page never sees the token or a download address.
	store, err := s.assets()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var account q3packages.Account
	if client := s.aubClient(); client != nil && client.Authenticated() {
		account = client
	}
	packages, err := assetref.BoundPackages(ctx, account, store, resolved)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	converted, sources, conversions, err := assetref.ConvertAPMapInputsRecorded(ctx, s.runner, resolved, sources)
	return converted, sources, conversions, packages, err
}

func ensureDir(dir string) string {
	// Best effort: a failure here surfaces as the MkdirTemp error immediately
	// below, which names the directory and the reason.
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// handleBuildPreview resolves every stage and starts nothing.
//
// It is the command preview: which tool provides each step, at which version,
// with which argv. Everything that can be checked without running is checked
// here, so a pipeline that would fail on its third step fails before the user
// has waited through two.
func (s *Server) handleBuildPreview(w http.ResponseWriter, r *http.Request) {
	var request buildRequestBody
	if !decodeJSON(w, r, &request) {
		return
	}
	runner, err := s.buildRunner(nil)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	inputs, sources, conversions, packages, releaseStage, err := s.resolveInputs(r.Context(), request)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// A preview starts nothing and keeps nothing: the stage goes with the answer.
	defer releaseStage()
	roots, rootSources, err := s.resolveRoots(request)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// The review of an editor's Quake 1 leak test shows the texture root the
	// build will be given (NEW_357), and fetches it now if it must: a bundle
	// that cannot be had is said here, before anybody presses Build.
	if conversion := conversions["source_map"]; request.LeakRequestID != "" &&
		conversion.Game == leakadapter.ProfileQuake1 &&
		s.matchesPendingLeakRequest(request.LeakRequestID, sources["source_map"]) {
		roots, rootSources, err = s.previewLeakTextureRoots(r.Context(), request, sources["source_map"], roots, rootSources)
		if err != nil {
			writeError(w, leakTextureStatus(err), err)
			return
		}
	}
	// Any other build of a saved Quake 1 or Quake II revision reads that
	// revision's verified textures (issue #9): the review says so, or says
	// why not, before anybody presses Build.
	var q2Textures *build.Q2Textures
	if request.LeakRequestID == "" {
		textures, err := s.buildAccountTextures(r.Context(), request, sources, conversions, inputs, roots, rootSources, true)
		if err != nil {
			writeError(w, buildTextureStatus(err), err)
			return
		}
		roots, rootSources, q2Textures = textures.Roots, textures.RootSources, textures.Q2
	}
	manifest, err := runner.Preview(build.Request{
		PipelineID:  request.Pipeline,
		Inputs:      inputs,
		Sources:     sources,
		Conversions: conversions,
		Packages:    packages,
		Roots:       roots,
		RootSources: rootSources,
		Q2Textures:  q2Textures,
		Options:     request.Options,
		Label:       request.Label,
		Strict:      request.Strict,
	})
	if err != nil {
		writeError(w, jobStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, manifest)
}

// handleBuildStart begins a build and returns as soon as it has an identity.
//
// 202 with the build id: everything after this is read back from
// /api/v1/build/runs/{id}, which reads the manifest off the disk. A response
// that waited for the build would be a response that timed out, and a page that
// only knew what it had been told in that response would be a page that
// forgets everything on reload.
func (s *Server) handleBuildStart(w http.ResponseWriter, r *http.Request) {
	var request buildRequestBody
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.Pipeline == "" {
		writeError(w, http.StatusBadRequest, errors.New("a build needs a pipeline id"))
		return
	}
	if s.refuseIfSwitching(w, request.Pipeline) {
		return
	}
	// The readiness the pipeline selectors show is the one enforced here: a
	// crafted or stale request for a pipeline whose setup is incomplete starts
	// nothing and leaves no failed build behind (NEW_310).
	if unready, ok := s.unreadyPipeline(request.Pipeline); ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "the pipeline " + request.Pipeline + " needs setup before it can build",
			"class":     "pipeline_not_ready",
			"readiness": unready.view(),
		})
		return
	}

	// One build per request at a time, whichever page or tab asked (NEW_365).
	claim, held := s.claimBuild(buildRequestKey(request))
	if claim == nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "this exact build is already running", "code": "already_running", "build": held,
		})
		return
	}
	// Released by the build's own goroutine once it ends; by this handler if
	// it never got that far.
	handedOver := false
	defer func() {
		if !handedOver {
			s.builds.release(claim)
		}
	}()

	// The inputs are resolved on the request's own context, before anything is
	// started: fetching a map from AUB is the part that can fail for reasons
	// the user must be told about immediately, and a build that had already
	// started would report them as a build failure instead.
	inputs, sources, conversions, packages, releaseStage, err := s.resolveInputs(r.Context(), request)
	if err != nil {
		writeError(w, aubStatus(err), err)
		return
	}
	// The stage is this build's own. Whichever way the handler leaves before the
	// build's goroutine exists, the handler removes it; after that the goroutine
	// does, the moment the runner has copied the inputs out and in any case when
	// the run ends: finished, failed or cancelled (issue #12).
	defer func() {
		if !handedOver {
			releaseStage()
		}
	}()
	roots, rootSources, err := s.resolveRoots(request)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	run := &buildRun{
		Label:     request.Label,
		Pipeline:  request.Pipeline,
		StartedAt: time.Now().UTC(),
		log:       newTailBuffer(liveLogBytes),
	}
	// Not the request's context: the build must survive the response. Cancelled
	// on shutdown, which is what Close is for.
	ctx, cancel := context.WithCancel(context.Background())
	run.cancel = cancel

	identified := make(chan string, 1)
	// Set below, once the editor's request is taken: a leak build tells the
	// editor which step is running (leakrelay.go).
	var leakRequest *aub.LeakTestLink
	var leakBinding *leakadapter.Binding
	// The job-owned texture copy a Quake 1 leak test compiles with; "" for
	// every other build.
	var leakTextures string
	announce := func(manifest *build.Manifest) {
		if leakRequest != nil {
			s.reportLeakBuild(*leakRequest, manifest)
		}
		if run.ID != "" || manifest.BuildID == "" {
			return
		}
		run.ID = manifest.BuildID
		s.builds.put(run)
		// Here and not when the handler hears of it: from this moment a read
		// can find this build, and a build can end before the handler runs.
		s.builds.named(claim, manifest.BuildID)
		identified <- manifest.BuildID
	}

	runner, err := s.buildRunner(announce)
	if err != nil {
		cancel()
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if request.LeakRequestID != "" {
		if !s.matchesPendingLeakRequest(request.LeakRequestID, sources["source_map"]) {
			cancel()
			writeError(w, http.StatusConflict, errors.New("the editor leak request expired or no longer matches this pinned map revision"))
			return
		}
		// What the page prepared is older than this press. The owner that showed
		// the request answers again, for this session, now (NEW_380).
		if pending := s.pendingLeakRequest(request.LeakRequestID); pending != nil {
			if _, _, _, refusal := s.leakRevision(r.Context(), *pending); refusal != nil {
				cancel()
				writeLeakRefusal(w, refusal)
				return
			}
		}
		// The same resolver the review used, on the bytes that were just
		// staged: the game the pinned APMap declares decides the pipeline. A
		// request that names another one — a stale page, a hand-made call —
		// starts nothing.
		conversion, converted := conversions["source_map"]
		binding, err := s.leakBindingForBuild(request.Pipeline, conversion, converted)
		if err != nil {
			cancel()
			writeError(w, http.StatusConflict, err)
			return
		}
		leakBinding = &binding
		// A Quake 1 leak test compiles with the texture bundle of the revision
		// it pinned, as Build & Run of that revision does (NEW_357). Fetched
		// before the request is used, so a refusal leaves it pending to retry.
		if binding.Game == leakadapter.ProfileQuake1 {
			roots, rootSources, leakTextures, err = s.leakTextureRoots(r.Context(), request, sources["source_map"],
				inputs["source_map"], roots, rootSources, run.log)
			if err != nil {
				cancel()
				writeError(w, leakTextureStatus(err), err)
				return
			}
		}
		configDir, err := s.configDir()
		if err != nil {
			cancel()
			removeLeakTextures(leakTextures)
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		consumed, err := leakintent.Consume(leakintent.Path(configDir), request.LeakRequestID, time.Now().UTC())
		if err != nil || consumed == nil {
			cancel()
			removeLeakTextures(leakTextures)
			writeError(w, http.StatusConflict, errors.New("the editor leak request was already used"))
			return
		}
		leakRequest = consumed
		// A build is starting for it: from here the same link opened again is
		// "already ran", not a second build and not a silent nothing (NEW_508).
		_ = leakintent.Used(leakintent.Path(configDir), consumed.RequestID, "", time.Now().UTC())
	}

	// Any other build of a saved Quake 1 or Quake II revision compiles with
	// that revision's verified textures (issue #9). Resolved before the build
	// is started, so a refusal is the answer to this press, not a failed build.
	var q2Textures *build.Q2Textures
	if request.LeakRequestID == "" {
		textures, err := s.buildAccountTextures(r.Context(), request, sources, conversions, inputs, roots, rootSources, false)
		if err != nil {
			cancel()
			writeError(w, buildTextureStatus(err), err)
			return
		}
		roots, rootSources, q2Textures, leakTextures = textures.Roots, textures.RootSources, textures.Q2, textures.Dir
		for _, note := range textures.Notes {
			_, _ = run.log.Write([]byte(note + "\n"))
		}
	}

	failed := make(chan error, 1)
	handedOver = true
	go func() {
		defer func() { s.builds.pass(run.ID, "exited") }()
		defer s.builds.release(claim)
		defer cancel()
		defer releaseStage()
		// The run's own copy of the textures goes with the run, however it
		// ended: finished, failed, cancelled.
		defer removeLeakTextures(leakTextures)
		manifest, err := runner.Run(ctx, build.Request{
			PipelineID:  request.Pipeline,
			Inputs:      inputs,
			Sources:     sources,
			Conversions: conversions,
			Packages:    packages,
			Roots:       roots,
			RootSources: rootSources,
			Q2Textures:  q2Textures,
			Options:     request.Options,
			Label:       request.Label,
			LeakTest:    leakBinding,
			Strict:      request.Strict,
			Mirror:      run.log,
			// The runner has its own copy of every input, and the conversion
			// manifest, once it has staged them.
			InputsStaged: releaseStage,
		})
		// However it ended, before anything slow that follows.
		releaseStage()
		s.builds.pass(run.ID, "returned")
		run.finish(manifest, err)
		// A leak test's failed compile step is an incident only when the run
		// found no leak (NEW_503): read now, before anything slow.
		if leakBinding != nil {
			s.settleLeakFailure(manifest)
		}
		// Before anything that follows, because none of it needs the request:
		// the delivery is about this build's id and can wait on a slow network,
		// and the texture copy is this run's own.
		s.builds.release(claim)
		if leakRequest != nil && manifest != nil && manifest.BuildID != "" && manifest.State.Terminal() {
			// The delivery is recorded beside the build, so the page can show
			// it apart from the compiler's verdict and send it again.
			// Which build the request became is remembered with the used
			// request, so the same link opened again points here (NEW_508).
			if dir, dirErr := s.configDir(); dirErr == nil {
				_ = leakintent.Used(leakintent.Path(dir), leakRequest.RequestID, manifest.BuildID, time.Now().UTC())
			}
			switch returned := s.deliverLeakResult(manifest.BuildID, *leakRequest); returned.State {
			case "returned":
			case leakReturnBlocked:
				// No result exists (NEW_515): the editor is told why instead.
				_, _ = run.log.Write([]byte("\nThe leak test could not run (" + returned.Reason +
					"), so there is no result; Companion tells the editor why.\n"))
			default:
				_, _ = run.log.Write([]byte("\nCompanion could not return the leak result to the editor: " + returned.Error + "\n"))
			}
		}
		if run.ID == "" {
			// It failed before it had a directory — an unresolvable pipeline,
			// a capability nothing provides. There is no manifest to point the
			// caller at, so the error is the whole answer.
			if err == nil {
				err = errors.New("the build ended without producing a manifest")
			}
			failed <- err
		}
	}()

	select {
	case id := <-identified:
		w.Header().Set("Location", "/api/v1/build/runs/"+id)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"build": id, "pipeline": request.Pipeline, "label": request.Label, "started": true,
		})
	case err := <-failed:
		writeError(w, jobStatus(err), err)
	case <-r.Context().Done():
		// The caller went away before the build was named. The build itself
		// carries on — it is already staging files — and will appear in the
		// list, because the list is read from disk.
		writeError(w, http.StatusRequestTimeout, r.Context().Err())
	}
}

func (s *Server) handleBuildList(w http.ResponseWriter, r *http.Request) {
	dir, err := s.buildsDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	manifests, err := build.List(dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.builds.observe("")
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 0 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("limit=%q is not a count", raw))
			return
		}
		if limit < len(manifests) {
			manifests = manifests[:limit]
		}
	}
	// Which of these this process is still running. A manifest left in
	// `running` by a previous run of the Companion is NOT running, and a page
	// that could not tell the difference would offer a Cancel button for a
	// build nothing is doing. Each row is decided the way the detail route
	// decides it; see answerBuild.
	items := make([]map[string]any, 0, len(manifests))
	for _, manifest := range manifests {
		answer := s.answerBuild(manifest)
		// diagnostic: a leak test, never offered as a level to play (NEW_365).
		item := map[string]any{"manifest": answer.manifest, "live": answer.live,
			"diagnostic": build.Diagnostic(answer.manifest)}
		// A leak test that answered worked: the list says what it found, not
		// "failed" (NEW_503, AUCOM #24). Only a failed one is read — a
		// succeeded compile is badged by its own state already.
		if !answer.live && answer.manifest.State == job.Failed {
			if verdict := s.leakVerdict(answer.manifest); verdict != "" {
				item["leak_verdict"] = verdict
				item["leak_found"] = verdict == leakadapter.OutcomeLeak
			}
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleBuildLatest answers "which build would Play latest build play" for one
// or more saved maps of the backend this Companion is signed in to (NEW_365).
// build.Latest is the one owner of the answer; this only reads the store.
//
//	GET /api/v1/build/latest?asset_id=<id>[&asset_id=<id>…][&family=quake1]
func (s *Server) handleBuildLatest(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	ids := query["asset_id"]
	if len(ids) == 0 || len(ids) > 100 {
		writeError(w, http.StatusBadRequest, errors.New("name between 1 and 100 maps with asset_id"))
		return
	}
	backend := s.backendAddress()
	if backend == "" {
		writeError(w, http.StatusConflict, errors.New("no Auto-Pigeon server is configured, so a saved map cannot be named"))
		return
	}
	dir, err := s.buildsDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	manifests, err := build.List(dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	assetType := query.Get("asset_type")
	items := make([]build.Selection, 0, len(ids))
	for _, id := range ids {
		items = append(items, build.Latest(manifests, build.MapIdentity{Backend: backend, AssetType: assetType, AssetID: id}, query.Get("family")))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleBuildGet(w http.ResponseWriter, r *http.Request) {
	dir, err := s.buildsDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	id := r.PathValue("id")
	manifest, err := build.Find(dir, id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	s.builds.observe(id)
	answer := s.answerBuild(manifest)
	manifest = answer.manifest
	body := map[string]any{"manifest": manifest, "live": answer.live}
	// The statement about the family this build was for, so the progress panel
	// can carry it and offer the report without a second request. Empty for a
	// family this build makes no claim about, and the page draws nothing then.
	body["maturity"] = describeMaturity(manifest.EngineFamily)
	body["maturity_message"] = maturity.Of(manifest.EngineFamily).Message
	// What each stage's program WAS, from the build's own record — the
	// executable's probed identity or the managed install it came from —
	// beside the profile named as the profile (AUCOM #49, NEW_633). The stage
	// row reads this, never the profile's name and version as the compiler.
	stepsRan := map[string]build.Ran{}
	for _, step := range manifest.Steps {
		if ran, known := manifest.StepRan(step); known {
			stepsRan[step.ID] = ran
		}
	}
	body["steps_ran"] = stepsRan
	if leak := s.leakTestView(manifest); leak != nil {
		body["leak_test"] = leak
	}
	if run := answer.run; run != nil {
		if answer.message != "" {
			body["error"] = answer.message
		}
		text, dropped := run.log.String()
		body["log"] = text
		body["log_dropped"] = dropped
	}
	writeJSON(w, http.StatusOK, body)
}

// handleBuildCancel stops the step that is running.
//
// Through the executor, by job id, so the process tree gets the same SIGTERM
// then SIGKILL any other cancelled job gets and the step records what happened.
// A build that this process is not running cannot be cancelled from here, and
// says so rather than pretending.
func (s *Server) handleBuildCancel(w http.ResponseWriter, r *http.Request) {
	service, ok := s.requireJobs(w)
	if !ok {
		return
	}
	dir, err := s.buildsDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	id := r.PathValue("id")
	manifest, err := build.Find(dir, id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	run, running := s.builds.get(id)
	if !running {
		writeError(w, http.StatusConflict, fmt.Errorf(
			"build %s is not running in this Companion; nothing here can stop it", id))
		return
	}
	// The manifest too: the runner writes the terminal one a moment before the
	// run is recorded as over, and a build in that moment has nothing to stop.
	if finished, _ := run.state(); finished || manifest.State.Terminal() {
		writeError(w, http.StatusConflict, fmt.Errorf("build %s has already finished", id))
		return
	}

	cancelled := make([]string, 0, 1)
	for _, step := range manifest.Steps {
		if step.JobID == "" || step.State != job.Running {
			continue
		}
		if _, err := service.Cancel(step.JobID); err != nil {
			writeError(w, jobStatus(err), fmt.Errorf("stopping the %s step: %w", step.ID, err))
			return
		}
		cancelled = append(cancelled, step.JobID)
	}
	if len(cancelled) == 0 {
		// Between two steps: nothing is running yet, so there is no process to
		// signal. The run's own context is what stops it going further.
		run.cancel()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"build": id, "cancelled_jobs": cancelled})
}

// handleBuildOutput serves one file a build published.
//
// Addressed by the pipeline's DECLARED OUTPUT NAME, not by a file name. The
// manifest records what each output is and where it landed, so the name in the
// URL selects a record and the record supplies the path — which means the path
// never has to be built out of anything a caller sent.
//
// The recorded path is then checked to be inside this build's own `output/`
// directory before it is opened. That check is not redundant with the first
// one: a manifest is a file on disk, and a file on disk is not something this
// handler gets to assume nothing has edited.
func (s *Server) handleBuildOutput(w http.ResponseWriter, r *http.Request) {
	dir, err := s.buildsDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	id, name := r.PathValue("id"), r.PathValue("name")
	manifest, err := build.Find(dir, id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}

	var record *build.FileRecord
	offered := make([]string, 0, len(manifest.Outputs))
	for index, output := range manifest.Outputs {
		offered = append(offered, output.Name)
		if output.Name == name {
			record = &manifest.Outputs[index]
		}
	}
	switch {
	case record == nil:
		writeError(w, http.StatusNotFound, fmt.Errorf(
			"build %s declares no output called %q; it declares %v", id, name, offered))
		return
	case record.Missing || record.Path == "":
		// A declared output that was not produced is a fact the manifest
		// records, not a missing file: an optional artifact that did not apply
		// and a required one that failed are both this, and the manifest says
		// which.
		writeError(w, http.StatusNotFound, fmt.Errorf(
			"build %s declared %q and did not produce it", id, name))
		return
	}

	root := filepath.Join(dir, id, "output")
	path := filepath.Clean(record.Path)
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		writeError(w, http.StatusForbidden, fmt.Errorf(
			"the manifest points %q at %s, which is not inside this build's output directory",
			name, path))
		return
	}

	file, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Never sniffed and never rendered: a build output is a tool's output, and
	// a browser that decided one was HTML would run it as a page on this origin.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(filepath.Base(path)))
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// Server.Close, which stops every build this process is running, is in
// lifecycle_api.go beside the rest of what a stopping Companion does.

// unreadyPipeline answers whether an installed pipeline cannot run here yet,
// with its readiness. An id that names no pipeline is left to the runner,
// which already refuses it with its own error.
func (s *Server) unreadyPipeline(id string) (readiness, bool) {
	runner, err := s.buildRunner(nil)
	if err != nil {
		return readiness{}, false
	}
	catalog, err := s.catalog()
	if err != nil {
		return readiness{}, false
	}
	entries, err := catalog.List()
	if err != nil {
		return readiness{}, false
	}
	set, _, err := s.bindings()
	if err != nil {
		return readiness{}, false
	}
	for _, entry := range entries {
		pipeline, isPipeline := entry.Profile.(*profile.PipelineProfile)
		if !isPipeline || entry.Profile.Metadata().ID != id {
			continue
		}
		state := pipelineReadiness(pipeline, runner.Resolver(), set)
		return state, !state.Ready
	}
	return readiness{}, false
}

// engineFitView is [engineFits] for every engine, keyed by profile id:
// `{"fits": true}` or `{"fits": false, "reason": "…"}`.
func engineFitView(family string, engines []job.CatalogEntry) map[string]any {
	view := make(map[string]any, len(engines))
	for _, entry := range engines {
		verdict := map[string]any{"fits": true}
		if err := engineFits(family, entry.Profile); err != nil {
			verdict = map[string]any{"fits": false, "reason": err.Error()}
		}
		view[entry.Profile.Metadata().ID] = verdict
	}
	return view
}
