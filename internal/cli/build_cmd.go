package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/build"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/config"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/converter"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/engine"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/job"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/leakadapter"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/maturity"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile/builtin"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/tooluse"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/web"
)

// `companion build` — run a pipeline, and read what a build did afterwards.
//
// `job run` runs one action. `build run` runs a pipeline: several actions in
// order, with the files wired between them and a manifest written down. Every
// process it starts is still a job, visible to `companion job show`, with its
// own logs and its own record — the build adds ordering, wiring and evidence,
// and nothing else.

const buildUsage = `usage:
  companion build run     --pipeline <id> [--input n=path]... [--root role=dir]... [--option step.name=v]... [--strict] [--json]
  companion build preview --pipeline <id> [same flags]     resolve every stage, start nothing
  companion build list    [--limit <n>] [--json]
  companion build show    <build-id> [--json]
  companion build latest  --map <asset-id> [--game <family>] [--backend <url>] [--id-only] [--json]
                                                           the build "Play latest build" plays for a saved map
  companion build pipelines [--json]                       what can be built on this machine
  companion build leak-pipeline --game <game> [--pin <id> | --unpin] [--json]
                                                           which pipeline answers that game's leak test
`

func runBuild(env *Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, buildUsage)
		return 2
	}
	rest := args[1:]
	switch args[0] {
	case "run":
		return buildRun(env, rest, false)
	case "preview":
		return buildRun(env, rest, true)
	case "list":
		return buildList(env, rest)
	case "show":
		return buildShow(env, rest)
	case "latest":
		return buildLatest(env, rest)
	case "pipelines":
		return buildPipelines(env, rest)
	case "leak-pipeline":
		return buildLeakPipeline(env, rest)
	case "-h", "--help", "help":
		fmt.Fprint(env.Stdout, buildUsage)
		return 0
	}
	fmt.Fprintf(env.Stderr, "error: unknown build subcommand %q\n\n", args[0])
	fmt.Fprint(env.Stderr, buildUsage)
	return 2
}

// stepOptions collects `--option <step>.<name>=<value>`.
//
// Qualified by step because a pipeline has several, and an unqualified name
// would be this command guessing which stage the user meant. The pipeline's own
// options are the defaults; these override one of them.
type stepOptions map[string]map[string]string

func (s stepOptions) String() string {
	var parts []string
	for step, options := range s {
		for name, value := range options {
			parts = append(parts, step+"."+name+"="+value)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

func (s stepOptions) Set(raw string) error {
	qualified, value, found := strings.Cut(raw, "=")
	if !found || strings.TrimSpace(qualified) == "" {
		return fmt.Errorf("%q is not `step.option=value`", raw)
	}
	step, name, qualifiedOK := strings.Cut(qualified, ".")
	if !qualifiedOK || step == "" || name == "" {
		return fmt.Errorf("%q does not say which step: write `step.option=value`", raw)
	}
	if s[step] == nil {
		s[step] = map[string]string{}
	}
	if _, repeated := s[step][name]; repeated {
		return fmt.Errorf("%q was given twice", qualified)
	}
	s[step][name] = value
	return nil
}

func (s stepOptions) orNil() map[string]map[string]string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// buildsDir is where this machine's builds live: beside the jobs, because they
// are the same kind of thing — a record of work done, kept until somebody
// clears it.
func buildsDir(env *Env, settings config.Config) (string, error) {
	jobsDir, _, _, err := statePaths(env, settings)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(jobsDir), "builds"), nil
}

func openRunner(env *Env, service *job.Service, settings config.Config) (*build.Runner, error) {
	dir, err := buildsDir(env, settings)
	if err != nil {
		return nil, err
	}
	_, _, bindingsPath, err := statePaths(env, settings)
	if err != nil {
		return nil, err
	}
	toolsRoot, err := settings.Tools()
	if err != nil {
		return nil, err
	}
	registry, err := tooluse.Open(toolsRoot)
	if err != nil {
		return nil, err
	}
	bundle, err := web.BundleRegistry(inspectSelf(env))
	if err != nil {
		return nil, err
	}
	// The same cross-process lease the server's builds take (01_NEW_368 §2):
	// a toolchain update in a running Companion waits for this build, and
	// this build waits — at most cliLeaseWait — for one already switching.
	// A map from Auto-Pigeon is compiled as the copy the bundled converter
	// checks and writes (internal/build mapconfine.go, NEW_434).
	mapConverter := converterRunner(env, nil)
	return build.New(build.Options{
		Service:   service,
		Dir:       dir,
		Bindings:  binding.Lookup(bindingsPath),
		Companion: env.Version,
		Lease:     web.ToolLeaser(registry, bundle, "companion build run", cliLeaseWait),
		CanonicalMap: func(ctx context.Context, source, destination string) ([]string, error) {
			return converter.CanonicalMap(ctx, mapConverter, source, destination)
		},
		PointEntities: func(ctx context.Context, path string) (int, error) {
			return converter.PointEntities(ctx, mapConverter, path)
		},
	})
}

// cliLeaseWait is how long `companion build run` waits for a toolchain that
// is switching version before it refuses, retryably.
const cliLeaseWait = 2 * time.Minute

func buildRun(env *Env, args []string, previewOnly bool) int {
	name := "build run"
	if previewOnly {
		name = "build preview"
	}
	set := newFlagSet(env, name)
	pipeline := set.String("pipeline", "", "pipeline profile id to build")
	label := set.String("label", "", "short name for this build in the list")
	inputs := pairs{}
	options := stepOptions{}
	set.Var(inputs, "input",
		"a pipeline input, as name=path or name=aub:<type>/<asset_id>[@<revision>][#<file>] (repeatable)")
	set.Var(options, "option", "override a step's option, as step.name=value (repeatable)")
	// `AUCOM/AUE/AUT 246I1`: a DIRECTORY a step declared, for this build only.
	// The parity half of the page's texture folder — "everything the page can
	// do, the CLI can do too" — and the way a verified texture bundle becomes
	// `-wadpath` without touching the binding the user granted.
	roots := pairs{}
	set.Var(roots, "root",
		"a directory a step declared, as role=path — for example content_root=/path/to/wads (repeatable)")
	strict := set.Bool("strict", false, "fail the build when any stage reports an error-severity diagnostic")
	quiet := set.Bool("quiet", false, "do not mirror the tools' output to the terminal")
	asJSON := set.Bool("json", false, "print the build manifest as JSON")
	if _, code, ok := parseFlags(env, set, args); !ok {
		return code
	}
	if *pipeline == "" {
		fmt.Fprintf(env.Stderr, "error: %s requires --pipeline\n", name)
		return 2
	}

	ctx, stop := signalContext()
	defer stop()

	service, settings, err := openJobs(ctx, env, !previewOnly, nil)
	if err != nil {
		return fail(env, err)
	}
	defer service.Close()
	runner, err := openRunner(env, service, settings)
	if err != nil {
		return fail(env, err)
	}

	// An `aub:` input is resolved BEFORE the build starts: `@current` becomes the
	// version it resolved to, the bytes are verified against their recorded
	// digest, and what the manifest records is that exact revision. A build
	// retried tomorrow reads the same revision out of the cache rather than
	// whatever is current then.
	// The staging directory is temporary and is removed when this command ends:
	// the runner COPIES every input into the build directory (because `vis` and
	// `light` rewrite the file they are handed), so what is left here after that
	// is a second copy nobody reads. The verified originals stay in the asset
	// cache, which is where a retry finds them.
	stage, err := os.MkdirTemp("", "aucom-aub-input-")
	if err != nil {
		return fail(env, err)
	}
	defer os.RemoveAll(stage)

	resolvedInputs, sources, conversions, packages, err := resolveAUBInputs(ctx, env, inputs.orNil(), stage)
	if err != nil {
		return fail(env, err)
	}

	requestRoots, rootSources, err := resolveBuildRoots(roots.orNil())
	if err != nil {
		return fail(env, err)
	}

	request := build.Request{
		PipelineID:  *pipeline,
		Inputs:      resolvedInputs,
		Sources:     sources,
		Conversions: conversions,
		Packages:    packages,
		Roots:       requestRoots,
		RootSources: rootSources,
		Options:     options.orNil(),
		Label:       *label,
		Strict:      *strict,
	}
	if !previewOnly && !*quiet {
		request.Mirror = env.Stdout
	}

	if previewOnly {
		manifest, err := runner.Preview(request)
		if err != nil {
			return fail(env, err)
		}
		if *asJSON {
			return printJSON(env, manifest)
		}
		printBuildPreview(env, manifest)
		for _, step := range manifest.Steps {
			if step.Error != "" {
				fmt.Fprintf(env.Stderr, "\nthis would not run yet: the %s step: %s\n", step.ID, step.Error)
				return 1
			}
		}
		return 0
	}

	manifest, runErr := runner.Run(ctx, request)
	if manifest == nil {
		return fail(env, runErr)
	}
	if *asJSON {
		if code := printJSON(env, manifest); code != 0 {
			return code
		}
	} else {
		printBuildOutcome(env, manifest)
	}
	if runErr != nil || !manifest.Succeeded() {
		return 1
	}
	return 0
}

func buildList(env *Env, args []string) int {
	set := newFlagSet(env, "build list")
	limit := set.Int("limit", 20, "how many builds to show")
	asJSON := set.Bool("json", false, "print the manifests as JSON")
	if _, code, ok := parseFlags(env, set, args); !ok {
		return code
	}
	settings, err := loadSettings(env)
	if err != nil {
		return fail(env, err)
	}
	dir, err := buildsDir(env, settings)
	if err != nil {
		return fail(env, err)
	}
	manifests, err := build.List(dir)
	if err != nil {
		return fail(env, err)
	}
	reconcileBuilds(env, manifests...)
	if *limit > 0 && len(manifests) > *limit {
		manifests = manifests[:*limit]
	}
	if *asJSON {
		return printJSON(env, manifests)
	}
	if len(manifests) == 0 {
		fmt.Fprintf(env.Stdout, "no builds yet. `companion build pipelines` lists what can be built.\n")
		return 0
	}
	for _, m := range manifests {
		fmt.Fprintf(env.Stdout, "%-26s %-10s %-32s %6dms  %s\n",
			m.BuildID, m.State, m.Pipeline.ID, m.DurationMS, m.Label)
	}
	return 0
}

// buildLatest is the page's "Play latest build" choice on the command line
// (NEW_365): the same owner, build.Latest, over the same store. It plays
// nothing; `companion engine stage --build <id>` stages what it names.
func buildLatest(env *Env, args []string) int {
	set := newFlagSet(env, "build latest")
	mapID := set.String("map", "", "the saved map's asset id")
	family := set.String("game", "", "only builds for this game family (quake1, quake2, quake3)")
	backend := set.String("backend", "", "the Auto-Pigeon server the map is on (default: the configured one)")
	idOnly := set.Bool("id-only", false, "print only the build id, and fail when there is none to play")
	asJSON := set.Bool("json", false, "print the selection as JSON")
	if _, code, ok := parseFlags(env, set, args); !ok {
		return code
	}
	if *mapID == "" {
		fmt.Fprintln(env.Stderr, "error: build latest needs --map <asset-id>")
		return 2
	}
	settings, err := loadSettings(env)
	if err != nil {
		return fail(env, err)
	}
	address := *backend
	if address == "" {
		if address, err = settings.AUB(); err != nil {
			return fail(env, err)
		}
	}
	dir, err := buildsDir(env, settings)
	if err != nil {
		return fail(env, err)
	}
	manifests, err := build.List(dir)
	if err != nil {
		return fail(env, err)
	}
	selection := build.Latest(manifests, build.MapIdentity{Backend: address, AssetType: "map", AssetID: *mapID}, *family)
	switch {
	case *asJSON:
		if code := printJSON(env, selection); code != 0 {
			return code
		}
	case *idOnly:
		if selection.State == build.LatestPlayable {
			fmt.Fprintln(env.Stdout, selection.BuildID)
		}
	case selection.State == build.LatestPlayable:
		fmt.Fprintf(env.Stdout, "%s  revision %d  %s  %s  finished %s\n", selection.BuildID, selection.Revision,
			selection.Family, selection.Pipeline, selection.FinishedAt.Format(time.RFC3339))
		if selection.NewerLeakTest > 0 {
			fmt.Fprintf(env.Stdout, "a leak test of revision %d is newer; it is a diagnostic and is not what plays\n", selection.NewerLeakTest)
		}
	default:
		fmt.Fprintln(env.Stdout, selection.Reason)
		if selection.BuildID != "" {
			fmt.Fprintf(env.Stdout, "latest normal build: %s\n", selection.BuildID)
		}
	}
	if selection.State != build.LatestPlayable {
		return 1
	}
	return 0
}

func buildShow(env *Env, args []string) int {
	set := newFlagSet(env, "build show")
	asJSON := set.Bool("json", false, "print the manifest as JSON")
	rest, code, ok := parseInterspersed(env, set, args)
	if !ok {
		return code
	}
	if len(rest) != 1 {
		fmt.Fprint(env.Stderr, "error: build show takes exactly one build id\n")
		return 2
	}
	settings, err := loadSettings(env)
	if err != nil {
		return fail(env, err)
	}
	dir, err := buildsDir(env, settings)
	if err != nil {
		return fail(env, err)
	}
	manifest, err := build.Find(dir, rest[0])
	if err != nil {
		return fail(env, err)
	}
	reconcileBuilds(env, manifest)
	if *asJSON {
		return printJSON(env, manifest)
	}
	printBuildOutcome(env, manifest)
	return 0
}

func buildPipelines(env *Env, args []string) int {
	set := newFlagSet(env, "build pipelines")
	asJSON := set.Bool("json", false, "print the list as JSON")
	if _, code, ok := parseFlags(env, set, args); !ok {
		return code
	}
	ctx, stop := signalContext()
	defer stop()
	service, settings, err := openJobs(ctx, env, false, nil)
	if err != nil {
		return fail(env, err)
	}
	defer service.Close()
	runner, err := openRunner(env, service, settings)
	if err != nil {
		return fail(env, err)
	}
	entries, err := service.Catalog().List()
	if err != nil {
		return fail(env, err)
	}

	type row struct {
		ID       string   `json:"id"`
		Version  string   `json:"version"`
		Name     string   `json:"name"`
		Summary  string   `json:"summary"`
		Trust    string   `json:"trust"`
		Steps    []string `json:"steps"`
		Missing  []string `json:"missing_capabilities,omitempty"`
		Runnable bool     `json:"runnable"`
		// Ready and Problems are what Profiles and Build & Run say about the same
		// pipeline (NEW_323D): every mandatory step's program asked of the same
		// checker, against this machine's bindings. Runnable only ever said that a
		// profile PROVIDES each capability, and printed "ready" for a pipeline whose
		// vis was the wrong program.
		Ready        bool          `json:"ready"`
		Problems     []stepProblem `json:"problems,omitempty"`
		Family       string        `json:"engine_family,omitempty"`
		Maturity     string        `json:"maturity,omitempty"`
		Capabilities []string      `json:"-"`
	}
	_, _, bindingsPath, err := statePaths(env, settings)
	if err != nil {
		return fail(env, err)
	}
	// No binding file is a machine where nothing has been chosen yet: every step then says so itself.
	bindings, err := binding.LoadFile(bindingsPath)
	if err != nil && !errors.Is(err, binding.ErrNoFile) {
		return fail(env, err)
	}
	checker := engine.Checker{Platform: currentPlatform()}
	var rows []row
	for _, entry := range entries {
		pipeline, isPipeline := entry.Profile.(*profile.PipelineProfile)
		if !isPipeline {
			continue
		}
		meta := entry.Profile.Metadata()
		family := documentFamily(pipeline)
		r := row{ID: meta.ID, Version: meta.Version, Name: meta.Name, Summary: meta.Summary,
			Trust: string(entry.Trust), Runnable: true,
			Family: family, Maturity: string(maturity.Of(family).State)}
		for _, step := range pipeline.Steps {
			r.Steps = append(r.Steps, step.ID)
			provider, action, provided := runner.Resolver().ProviderForStep(step)
			if !provided {
				r.Missing = append(r.Missing, step.Capability)
				r.Runnable = false
				continue
			}
			if step.Optional {
				continue // an optional stage that cannot start is skipped, not a reason to refuse the pipeline
			}
			tool, exists := runner.Resolver().EntryForStep(step)
			if !exists {
				continue
			}
			local, _ := bindings.Find(provider.Metadata().ID)
			for _, problem := range checker.Check(tool.Profile, tool.Trust, tool.Digest, local, action.ID) {
				r.Problems = append(r.Problems, stepProblem{Step: step.ID, Fault: string(problem.Fault),
					Summary: problem.Summary, Fix: problem.Fix})
			}
		}
		r.Ready = r.Runnable && len(r.Problems) == 0
		rows = append(rows, r)
	}
	if *asJSON {
		return printJSON(env, rows)
	}
	if len(rows) == 0 {
		fmt.Fprint(env.Stdout, "no pipeline profiles are installed.\n")
		return 0
	}
	families := map[string]bool{}
	for _, r := range rows {
		status := "ready"
		if !r.Runnable {
			status = "needs " + strings.Join(r.Missing, ", ")
		} else if !r.Ready {
			status = "needs setup"
		}
		badge := maturityBadge(r.Family)
		fmt.Fprintf(env.Stdout, "%-32s %-8s %-9s %-24s %-8s %s\n",
			r.ID, r.Version, r.Trust, strings.Join(r.Steps, " -> "), status, badge)
		if badge != "" {
			families[r.Family] = true
		}
		for _, problem := range r.Problems {
			fmt.Fprintf(env.Stdout, "    %s (%s): %s\n", problem.Step, problem.Fault, problem.Summary)
		}
	}
	for _, family := range sortedFamilies(families) {
		fmt.Fprintln(env.Stdout)
		printMaturityNote(env, family, "")
	}
	return 0
}

// stepProblem is one reason a pipeline's mandatory step cannot start on this
// machine, in the words Profiles uses for it.
type stepProblem struct {
	Step    string `json:"step"`
	Fault   string `json:"fault"`
	Summary string `json:"summary"`
	Fix     string `json:"fix"`
}

func printBuildPreview(env *Env, m *build.Manifest) {
	fmt.Fprintf(env.Stdout, "pipeline  %s %s (%s)\n", m.Pipeline.ID, m.Pipeline.Version, m.Pipeline.Trust)
	fmt.Fprintf(env.Stdout, "          %s\n", m.Pipeline.Digest)
	// Before the command a user is about to approve, not after it.
	printMaturityNote(env, m.EngineFamily, "          ")
	for _, tool := range m.Tools {
		// Before the run: the program that is set up, then the profile named as
		// the profile (AUCOM #49) — its build number is what it was written for.
		fmt.Fprintf(env.Stdout, "tool      %s — set up: %s\n", tool.Profile.ID, setUpLabel(tool.Ran("")))
		fmt.Fprintf(env.Stdout, "          profile %s\n", tool.ProfileLabel())
	}
	for _, step := range m.Steps {
		fmt.Fprintf(env.Stdout, "\nstep %s — %s\n", step.ID, step.Title)
		fmt.Fprintf(env.Stdout, "  capability %s -> %s/%s\n", step.Capability, step.Profile.ID, step.ActionID)
		if step.Command != nil {
			fmt.Fprintf(env.Stdout, "  in %s\n  %s\n", step.Command.WorkingDir, step.Command.Shell)
		}
		if step.PreviewDifference != "" {
			fmt.Fprintf(env.Stdout, "  (%s)\n", step.PreviewDifference)
		}
		if step.Error != "" {
			fmt.Fprintf(env.Stdout, "  error: %s\n", step.Error)
		}
	}
}

func printBuildOutcome(env *Env, m *build.Manifest) {
	if warned := m.Warnings(); m.Succeeded() && warned > 0 {
		// Exit 0 with warnings is not a finished map: say so on the line a person reads first.
		fmt.Fprintf(env.Stdout, "\nbuild %s — %s with %d warning(s): not a complete result; read the warnings below\n", m.BuildID, m.State, warned)
	} else {
		fmt.Fprintf(env.Stdout, "\nbuild %s — %s\n", m.BuildID, m.State)
	}
	fmt.Fprintf(env.Stdout, "  pipeline  %s %s (%s)\n", m.Pipeline.ID, m.Pipeline.Version, m.Pipeline.Trust)
	printMaturityNote(env, m.EngineFamily, "  ")
	if m.Error != "" {
		fmt.Fprintf(env.Stdout, "  error     %s\n", m.Error)
	}
	if m.FailureClass != "" {
		// The kind of failure, as a token, beside the sentence: what a script
		// or a page tells apart without reading the wording.
		fmt.Fprintf(env.Stdout, "  class     %s\n", m.FailureClass)
	}
	for _, tool := range m.Tools {
		// The build that ran, from the evidence the record holds — never the
		// profile's `tool_version`, which is what the document was written for
		// (AUCOM #49, NEW_633). The profile is named on its own line.
		ran := tool.Ran("")
		fmt.Fprintf(env.Stdout, "  tool      %s via %s\n", ran.Label, orNone(string(tool.Acquisition)))
		fmt.Fprintf(env.Stdout, "  profile   %s\n", ran.Profile)
		for _, exe := range tool.Executables {
			fmt.Fprintf(env.Stdout, "            %-9s %s\n", exe.Name, orNone(exe.SHA256))
		}
	}
	for _, input := range m.Inputs {
		fmt.Fprintf(env.Stdout, "  input     %-12s %s\n", input.Name, input.SHA256)
		printConversion(env, input.Conversion)
	}
	printBuildRoots(env, m)
	printGameData(env, m)
	for _, step := range m.Steps {
		state := string(step.State)
		if step.Skipped {
			state = "skipped"
		}
		fmt.Fprintf(env.Stdout, "\n  step %-8s %-10s %6dms  job %s\n", step.ID, state, step.DurationMS, step.JobID)
		if step.Command != nil {
			fmt.Fprintf(env.Stdout, "    %s\n", step.Command.Shell)
		}
		if step.Command != nil {
			fmt.Fprintf(env.Stdout, "    preview matched: %t\n", step.PreviewMatched)
		}
		if step.Error != "" {
			fmt.Fprintf(env.Stdout, "    error: %s\n", step.Error)
		}
		if step.FailureClass != "" {
			fmt.Fprintf(env.Stdout, "    class: %s\n", step.FailureClass)
		}
		for _, d := range step.Diagnostics {
			fmt.Fprintf(env.Stdout, "    %-8s %s\n", d.Severity, firstNonEmpty(d.Message, d.Raw))
			if d.Hint != "" {
				fmt.Fprintf(env.Stdout, "             %s\n", d.Hint)
			}
		}
		for _, out := range step.Outputs {
			if out.Missing {
				if !out.Optional {
					fmt.Fprintf(env.Stdout, "    %-10s not produced\n", out.Name)
				}
				continue
			}
			fmt.Fprintf(env.Stdout, "    %-10s %8d  %s\n", out.Name, out.Size, out.SHA256)
		}
	}
	if len(m.Outputs) > 0 {
		fmt.Fprint(env.Stdout, "\n  published\n")
		for _, out := range m.Outputs {
			if out.Missing {
				fmt.Fprintf(env.Stdout, "    %-12s not produced%s\n", out.Name, optionalNote(out.Optional))
				continue
			}
			fmt.Fprintf(env.Stdout, "    %-12s %s\n", out.Name, out.Path)
		}
	}
	if m.ReproducibleKey != "" {
		fmt.Fprintf(env.Stdout, "\n  recipe key       %s\n", m.ReproducibleKey)
	}
	if m.Directory != "" {
		fmt.Fprintf(env.Stdout, "  manifest         %s\n", filepath.Join(m.Directory, build.ManifestFileName))
	}
}

// setUpLabel is Ran's label before a run: nothing has run yet, so a record
// with nothing to say says the version is unknown, not "not recorded".
func setUpLabel(ran build.Ran) string {
	if ran.Source == build.RanNotRecorded {
		return "version unknown until the program is checked"
	}
	return ran.Label
}

func optionalNote(optional bool) string {
	if optional {
		return " (optional)"
	}
	return ""
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// reconcileBuilds records builds a stopped Companion left `running`, from the
// job records they point at; see build.Reconcile. A build another Companion is
// running still has live jobs and is not touched.
func reconcileBuilds(env *Env, manifests ...*build.Manifest) {
	settings, err := loadSettings(env)
	if err != nil {
		return
	}
	jobsDir, _, _, err := statePaths(env, settings)
	if err != nil {
		return
	}
	store, err := job.OpenStore(jobsDir)
	if err != nil {
		return
	}
	for _, manifest := range manifests {
		if manifest.Directory != "" && build.Reconcile(manifest, store.Load, time.Now()) {
			_ = manifest.Save(manifest.Directory)
		}
	}
}

// resolveBuildRoots turns `--root role=path` pairs into a build request's
// roots.
//
// It records each one as a local directory the user pointed at. A verified AUB
// texture bundle carries an identity, and the CLI has no way to receive one on
// a command line — so nothing here invents a [build.BundleRef]. The Build & Run
// coordinator, which HAS the verified bundle, supplies that record itself; a
// CLI `--root` is honestly what it is, and `build show` says so.
func resolveBuildRoots(roots map[string]string) (map[string]string, map[string]build.RootSource, error) {
	if len(roots) == 0 {
		return nil, nil, nil
	}
	out := make(map[string]string, len(roots))
	sources := make(map[string]build.RootSource, len(roots))
	for role, path := range roots {
		trimmed := strings.TrimSpace(path)
		if trimmed == "" {
			return nil, nil, fmt.Errorf("--root %s= has no directory after the `=`", role)
		}
		absolute, err := filepath.Abs(trimmed)
		if err != nil {
			return nil, nil, fmt.Errorf("--root %s: %w", role, err)
		}
		out[role] = absolute
		sources[role] = build.RootSource{Kind: build.RootFromLocalDirectory}
	}

	return out, sources, nil
}

// printBuildRoots says which directories a build was given, and what filled
// them. A bundle is printed by its identity — map, revision, digest, the
// declaration in order — because that is the half that means anything to
// somebody reading this manifest on another machine.
func printBuildRoots(env *Env, m *build.Manifest) {
	for _, root := range m.Roots {
		fmt.Fprintf(env.Stdout, "  root      %-12s %s (%s)\n", root.Role, root.Path, orNone(string(root.Access)))
		switch {
		case root.Source == nil:
			continue
		case root.Source.Bundle != nil:
			bundle := root.Source.Bundle
			ready := "not compiler-ready"
			if bundle.CompilerReady {
				ready = "compiler-ready"
			}
			fmt.Fprintf(env.Stdout, "            AUB map %s revision %d, bundle %s, %s\n",
				bundle.MapID, bundle.Revision, bundle.Digest, ready)
			for order, name := range bundle.WADsDeclared {
				fmt.Fprintf(env.Stdout, "            wad %d      %s\n", order, name)
			}
			for _, refusal := range bundle.CompilerRefusals {
				fmt.Fprintf(env.Stdout, "            refused   %s\n", refusal)
			}
		default:
			fmt.Fprintf(env.Stdout, "            %s\n", root.Source.Kind)
		}
	}
}

// printConversion says what an input was converted from: the APMap's own
// identity and digest, and the extractor's conversion manifest when it wrote
// one. Nothing for an input that was a `.map` to begin with.
func printConversion(env *Env, c *build.Conversion) {
	if c == nil {
		return
	}
	verified := "UNVERIFIED"
	if c.ConverterVerified {
		verified = "verified"
	}
	fmt.Fprintf(env.Stdout, "            converted from %s %s (%s, revision %d) by the %s extractor, %s\n",
		c.From, c.SourceSHA256, orNone(c.DocumentID), c.DocumentRevision, orNone(c.ConvertedBy), verified)
	if c.Manifest != nil {
		fmt.Fprintf(env.Stdout, "            %s %s — %d shader(s), %d model(s), %d warning(s)\n",
			c.Manifest.Name, c.Manifest.SHA256, c.Manifest.Shaders, c.Manifest.Models, c.Manifest.Warnings)
	}
}

// printGameData prints what a Quake III build staged: the mod directory name,
// and for each approved folder the game directories it had, every PK3 with
// its digest, the loose file count and what was left out. It is what the
// compiler was given INSTEAD of the folders above it.
func printGameData(env *Env, m *build.Manifest) {
	if m.GameData == nil {
		return
	}
	fsGame := "none (a plain base-game map)"
	if m.GameData.FSGame != "" {
		fsGame = m.GameData.FSGame
	}
	fmt.Fprintf(env.Stdout, "  game data base game %s, fs_game %s, staged by %s\n", m.GameData.BaseGame, fsGame, m.GameData.Method)
	for _, root := range m.GameData.Roots {
		fmt.Fprintf(env.Stdout, "            %s -> %s\n", root.Role, root.Path)
		for _, game := range root.Games {
			if !game.Present {
				fmt.Fprintf(env.Stdout, "              %s/ not present\n", game.Name)
				continue
			}
			fmt.Fprintf(env.Stdout, "              %s/ %d archive(s), %d loose file(s), %d bytes loose\n",
				game.Name, len(game.Archives), game.LooseFiles, game.LooseBytes)
			for _, archive := range game.Archives {
				fmt.Fprintf(env.Stdout, "                %-24s %10d  %s  %d member(s)\n",
					archive.Name, archive.Size, archive.SHA256, archive.Entries)
			}
			for _, skipped := range game.Skipped {
				fmt.Fprintf(env.Stdout, "                not staged: %s (%s)\n", skipped.Path, skipped.Reason)
			}
			if game.SkippedMore > 0 {
				fmt.Fprintf(env.Stdout, "                not staged: %d more\n", game.SkippedMore)
			}
		}
	}
	// The packages the saved map binds, each by the digest it was verified at:
	// what makes this build a build of THAT map's content.
	for _, bound := range m.GameData.Packages {
		state := "staged"
		if !bound.Staged {
			state = "NOT staged: " + bound.Reason
		}
		fmt.Fprintf(env.Stdout, "            bound package %s/%s %s (%d bytes, %d member(s), from the %s) — %s\n",
			bound.Root, bound.ArchiveName, bound.SHA256, bound.Size, bound.Entries, orNone(bound.Origin), state)
	}
	for _, finding := range m.GameData.Findings {
		fmt.Fprintf(env.Stdout, "            %s: %s\n", finding.Class, finding.Message)
	}
}

// buildLeakPipeline is the page's "Choose the leak-test pipeline" for a
// terminal (NEW_310, HITL 2026-10-06; CLI parity NEW_310A): what is pinned for
// a game, which installed pipelines could be, and — with --pin or --unpin —
// the change, written to config.json through the one settings writer. A
// pipeline that cannot answer that game's leak test is refused by name, as the
// page refuses it; nothing is ever pinned for the user.
func buildLeakPipeline(env *Env, args []string) int {
	set := newFlagSet(env, "build leak-pipeline")
	game := set.String("game", "", "the game: quake1 or quake3")
	pin := set.String("pin", "", "pin this pipeline id for the game")
	unpin := set.Bool("unpin", false, "remove the game's pin")
	asJSON := set.Bool("json", false, "print as JSON")
	if _, code, ok := parseFlags(env, set, args); !ok {
		return code
	}
	if *pin != "" && *unpin {
		fmt.Fprintln(env.Stderr, "error: --pin and --unpin are two different changes; choose one")
		return 2
	}
	adapter, err := leakadapter.ForProfile(strings.TrimSpace(*game))
	if err != nil {
		return fail(env, err)
	}
	ctx, stop := signalContext()
	defer stop()
	service, settings, err := openJobs(ctx, env, false, nil)
	if err != nil {
		return fail(env, err)
	}
	defer service.Close()
	entries, err := service.Catalog().List()
	if err != nil {
		return fail(env, err)
	}
	type choice struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Builtin bool     `json:"builtin"`
		Steps   []string `json:"steps"`
	}
	var choices []choice
	eligible := map[string]string{}
	for _, entry := range entries {
		pipeline, isPipeline := entry.Profile.(*profile.PipelineProfile)
		if !isPipeline {
			continue
		}
		meta := entry.Profile.Metadata()
		if _, err := adapter.Bind(build.LeakPipeline(meta.ID, pipeline)); err != nil {
			eligible[meta.ID] = err.Error()
			continue
		}
		eligible[meta.ID] = ""
		steps := make([]string, 0, len(pipeline.Steps))
		for _, step := range pipeline.Steps {
			steps = append(steps, step.ID)
		}
		choices = append(choices, choice{ID: meta.ID, Name: meta.Name, Builtin: adapter.Ships(meta.ID), Steps: steps})
	}
	// The game's built-in pipeline, then the rest:
	// the page's order.
	rank := func(c choice) int {
		switch {
		case c.ID == adapter.PipelineID:
			return 0
		case c.Builtin:
			return 1
		}
		return 2
	}
	sort.SliceStable(choices, func(i, j int) bool { return rank(choices[i]) < rank(choices[j]) })

	// A pin on a retired built-in pipeline means its replacement (NEW_380), as it
	// does on the page.
	pinned := settings.LeakTestPipelines[adapter.Profile]
	if pinned != "" {
		pinned = builtin.Current(pinned, func(id string) bool { _, installed := eligible[id]; return installed })
	}
	if *pin != "" || *unpin {
		if *pin != "" {
			why, installed := eligible[*pin]
			switch {
			case !installed:
				return fail(env, fmt.Errorf("the pipeline %q is not installed", *pin))
			case why != "":
				return fail(env, fmt.Errorf("%s cannot be the %s leak test: %s", *pin, adapter.Profile, why))
			}
		}
		updated, err := updateSettings(env, func(c *config.Config) error {
			if *unpin {
				delete(c.LeakTestPipelines, adapter.Profile)
				return nil
			}
			if c.LeakTestPipelines == nil {
				c.LeakTestPipelines = map[string]string{}
			}
			c.LeakTestPipelines[adapter.Profile] = *pin
			return nil
		})
		if err != nil {
			return fail(env, err)
		}
		pinned = updated.LeakTestPipelines[adapter.Profile]
	}
	if *asJSON {
		return printJSON(env, map[string]any{"game": adapter.Profile, "pinned": pinned, "choices": choices})
	}
	if pinned == "" {
		fmt.Fprintf(env.Stdout, "%s leak tests: nothing pinned; the next request asks which pipeline to use\n", adapter.Profile)
	} else {
		fmt.Fprintf(env.Stdout, "%s leak tests: %s\n", adapter.Profile, pinned)
	}
	for _, c := range choices {
		mark := " "
		if c.ID == pinned {
			mark = "*"
		}
		fmt.Fprintf(env.Stdout, "  %s %s  %s  (runs %s)\n", mark, c.ID, c.Name, strings.Join(c.Steps, ", "))
	}
	return 0
}
