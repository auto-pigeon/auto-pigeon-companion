package job

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// SchemaVersion versions the stored job record.
//
// Local state, like a binding: it only has to be readable by the next build of
// this program, not by anybody else's. A record this build does not fully
// understand is refused rather than half-read, because a job record is what
// says whether something ran.
const SchemaVersion = "aucom.job/1.7"

// SupportedSchemaVersions is every job record format this build reads, oldest
// first.
//
// 1.1 added `installs`: which downloaded packages a job ran. The Companion has
// downloaded no program since 2026-09-23, so nothing writes it; it is still
// read, because the store is decoded strictly and an old record must load.
// 1.2 added `session_role`: whether the job is a client, a listen server or a
// dedicated server. A record without it is a record from before engine
// profiles distinguished them, and reading it as "unknown" is true — but a
// running server that a job list showed as an ordinary process is exactly the
// thing the field exists to stop, so the version is named rather than inferred.
// 1.3 added `sidecar_logs` — the transcripts a tool writes beside its outputs,
// which the live output view reads while it runs — and `custom_args`, the
// argument tokens this machine's profile setup appended (NEW_265). A record
// without them is one from before either existed, and reads as "none".
// 1.4 added `stage_args` on the request: the tokens the pipeline STAGE this
// job runs for was given, which a retry must carry because the stage, not the
// tool, owns them.
// 1.5 added `launch` — which store, on which boot, under which supervisor the
// job was admitted and its program started — and `recovery`, what a recovery
// pass decided about it (NEW_326). A record without `launch` was written by a
// build that did not record it, and recovery reads that as "ownership cannot
// be proved": it is still listed, shown and retried, and nothing it names is
// ever signalled.
// 1.6 added `resources`: the peak CPU and memory the executor's sampler saw of
// a tool's processes, and how they were measured (NEW_365) — a summary, never
// the per-second readings. A record without it was not measured.
// 1.7 added `command.program`: the SHA-256 of the executable the supervisor
// verified immediately before it started the process, and what that digest was
// held against — the installation record, the MANIFEST.json of a folder the
// person chose, or nothing (AUCOM #14). A record without it was written by a
// build that did not hash the program, which reads as "not recorded".
var SupportedSchemaVersions = []string{"aucom.job/1.0", "aucom.job/1.1", "aucom.job/1.2", "aucom.job/1.3", "aucom.job/1.4", "aucom.job/1.5", "aucom.job/1.6", "aucom.job/1.7"}

// SchemaSupported reports whether this build reads a job record format.
func SchemaSupported(version string) bool {
	for _, v := range SupportedSchemaVersions {
		if v == version {
			return true
		}
	}
	return false
}

// Request is a submission: which action of which profile, with which inputs.
//
// It carries no paths of its own beyond the ones a user chose, and no
// credentials. Everything else — where the tool is, where the roots are — comes
// from the local binding, which is machine state and is not part of the
// request.
type Request struct {
	ProfileID string `json:"profile_id"`
	ActionID  string `json:"action_id"`
	// Inputs maps a declared input name to a file on this machine.
	Inputs map[string]string `json:"inputs,omitempty"`
	// Options and Runtime are the user's choices, checked against the action's
	// declarations by the resolver.
	Options map[string]string `json:"options,omitempty"`
	Runtime map[string]string `json:"runtime,omitempty"`
	// Executables and Roots override the local binding for this one job. They
	// are how a user points the Companion at a copy of a tool they already have
	// before any acquisition mechanism exists.
	Executables map[string]string `json:"executables,omitempty"`
	Roots       map[string]string `json:"roots,omitempty"`
	// StageArgs are the argument tokens of the pipeline stage this job runs
	// for (the pipeline binding's `step_arguments`). They are appended where a
	// tool's own recorded tokens go and are checked by the resolver's
	// [profile.ValidateCustomArgs] like those: one argv element each, never a
	// template, never a shell line. Empty for a job that is not a stage.
	StageArgs []string `json:"stage_args,omitempty"`
	// Label is a short human name for the job list. Optional.
	Label string `json:"label,omitempty"`
	// RetryOf names the job this one repeats. Set by Retry, never by a caller:
	// an interrupted job is never re-run in place, it is copied into a new one
	// so the record of what happened the first time survives.
	RetryOf string `json:"retry_of,omitempty"`
	// CorrelationID is the cross-stack correlation id the submitter carried
	// (header X-Auto-Pigeon-Correlation-Id), if any. NOT persisted — `json:"-"`
	// — so the record format is unchanged: it lives in the running service
	// only, long enough for a failure report to carry it.
	CorrelationID string `json:"-"`
	// FailureReportedBy names who reports this job's failure INSTEAD of the
	// service's OnFinished listener, which then raises nothing for it. A leak
	// test's compile step sets it (internal/build, NEW_503): a compiler that
	// found a leak exits non-zero, and that is the test's answer, not a fault —
	// so the build reads the verdict first and reports the job only when no
	// leak was found. NOT persisted, like CorrelationID: the job store is
	// decoded strictly and an older Companion must keep reading it.
	FailureReportedBy string `json:"-"`
}

// EnvSource says where one environment variable's value came from.
type EnvSource string

const (
	// EnvFromDocument: the profile's `environment.set`, rendered.
	EnvFromDocument EnvSource = "document"
	// EnvFromHost: named in `environment.inherit` and passed through. The
	// value is deliberately not recorded — see [EnvEntry].
	EnvFromHost EnvSource = "host"
	// EnvFromExecutor: set by this package, the same way for every job.
	EnvFromExecutor EnvSource = "executor"
)

// EnvEntry is one environment variable in a command preview.
//
// A host-inherited variable records its name and not its value. The profile
// validator already refuses to inherit anything that reads like a credential,
// but "already refused the obvious ones" is not a reason to write the rest into
// a file that a user will later attach to a bug report.
type EnvEntry struct {
	Name   string    `json:"name"`
	Value  string    `json:"value,omitempty"`
	Source EnvSource `json:"source"`
}

// CommandPreview is the normalized argv a job will run, or ran.
//
// It is the same value the executor passes to the operating system, not a
// re-rendering of it: [Preview] and [Service.Submit] resolve through exactly
// one function, so a preview a user approved cannot differ from what starts.
// Display is the only thing the quoted form is for; nothing re-executes it.
type CommandPreview struct {
	Executable string     `json:"executable"`
	Args       []string   `json:"args"`
	WorkingDir string     `json:"working_dir"`
	Env        []EnvEntry `json:"env,omitempty"`
	// Digest identifies the command by what it does, from profile.Command.
	Digest string `json:"digest"`
	// Program is what was known about the executable's own bytes when the
	// process was started. Nil when nothing was asked (a record from before
	// 1.7) or the job was refused before a process.
	Program *ProgramEvidence `json:"program,omitempty"`
	// Shell is the approximate shell rendering, for display only.
	Shell string `json:"shell"`
}

// ProgramEvidence is the identity of the executable a job started: the digest
// of the bytes that the pre-start check read, and what the check held them
// against. It is recorded on the job because the folder it ran from can be
// changed or deleted afterwards, and "which compiler was this" is a question a
// record has to be able to answer on its own.
type ProgramEvidence struct {
	// SHA256 is "sha256:<hex>".
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// Basis is what the digest was held against: "install_record" (a
	// toolchain installation the Companion made), "manifest" (a folder the
	// person chose that still carries its archive's MANIFEST.json) or "none"
	// (nothing declares what the program should be).
	Basis string `json:"basis"`
	// Files is how many files that declaration covered; zero when none.
	Files int `json:"files,omitempty"`
}

// Artifact is one collected output.
type Artifact struct {
	// Name is the declared output name; Role is its artifact role.
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
	// Path is where the file was published, outside the workspace, so it
	// survives the workspace being cleaned up.
	Path     string `json:"path,omitempty"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
	Optional bool   `json:"optional,omitempty"`
	// Missing records an output the action declared and did not produce. An
	// optional one is a fact; a required one is why the job failed.
	Missing bool `json:"missing,omitempty"`
	// Truncated says only the END of the file was kept: it was longer than the
	// bound on a file published from the job's HOME (an engine's console log).
	Truncated bool `json:"truncated,omitempty"`
}

// SidecarLog is one declared transcript file of a job.
type SidecarLog struct {
	// Name is the declared output's name, which is also the artifact it is
	// published as when the job ends.
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	// Path is where the tool writes it, inside the job's workspace.
	Path string `json:"path"`
}

// Diagnostic is one line of output a rule recognised.
type Diagnostic struct {
	RuleID   string           `json:"rule_id"`
	Severity profile.Severity `json:"severity"`
	Stream   string           `json:"stream"`
	Line     int              `json:"line"`
	// Message is the rule's own sentence, or the matched line when it has none.
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	// Raw is the matched line as the user view renders it: valid UTF-8, control
	// characters removed, secrets redacted.
	Raw string `json:"raw"`
	// Class is the rule's own `class`, when it declares one: what kind of
	// finding this is, as a token. Fatal is the rule's `fatal`: this line is
	// why a job that exited 0 failed.
	Class string `json:"class,omitempty"`
	Fatal bool   `json:"fatal,omitempty"`
}

// StreamLog is what was captured from one output stream.
type StreamLog struct {
	// Bytes is how much the program wrote; Stored is how much was kept.
	Bytes  int64 `json:"bytes"`
	Stored int64 `json:"stored"`
	// Dropped is the middle of a flood: bytes read, counted, and not kept.
	Dropped int64 `json:"dropped"`
	Lines   int64 `json:"lines"`
	// Truncated is Dropped > 0, recorded as its own member so a reader does
	// not have to know that.
	Truncated bool `json:"truncated"`
	// File is the raw log's name inside the job directory. Raw means the bytes
	// the program wrote, invalid UTF-8 and all.
	File string `json:"file,omitempty"`
}

// Owner identifies the process that is supervising a job.
//
// Only the pid is ever written; `run` is read for old records and has never
// been set. Recovery does not trust either: who launched a job, and whether
// that supervisor is still alive, is [Launch].
type Owner struct {
	PID int    `json:"pid,omitempty"`
	Run string `json:"run,omitempty"`
}

// ProcessIdentity is a started program as the operating system knows it: its
// pid, which is also its process group, and when the kernel started it. A pid
// alone is not an identity — it is reused — so a zero StartTicks means "cannot
// be verified here" and recovery then leaves the process alone.
type ProcessIdentity struct {
	PID        int    `json:"pid,omitempty"`
	StartTicks uint64 `json:"start_ticks,omitempty"`
}

// FileIdentity is a directory as its filesystem knows it: the device and the
// inode. A copy — cp, rsync, a backup restored, a snapshot mounted elsewhere —
// is a new inode or another device, whatever its path and contents; a rename
// keeps the inode and changes the path. Zero means it could not be read here.
type FileIdentity struct {
	Device uint64 `json:"device,omitempty"`
	Inode  uint64 `json:"inode,omitempty"`
}

// Launch is where, and under whom, a job was admitted and its program started.
//
// Process identity says WHICH process a record names; Launch says whether THIS
// store started it. A copy of the store copies the record, pid, start time and
// all — so recovery signals a recorded process only when the store reading the
// record is the one that wrote it (the same canonical path, the same store and
// job directory inodes), on the same boot and pid namespace, and the supervisor
// that launched it is verifiably gone. Anything less leaves it alone (NEW_326;
// the decision table is [assessRecovery]). Nothing here is a secret and none
// of it is portable: it is the opposite of a credential, a fact a copy can
// carry and can never make true again.
type Launch struct {
	// Store is the store root's canonical path when the job was launched, every
	// symlink resolved; StoreFile and JobFile are the store root and this job's
	// directory as the filesystem identified them.
	Store     string       `json:"store,omitempty"`
	StoreFile FileIdentity `json:"store_file"`
	JobFile   FileIdentity `json:"job_file"`
	// Boot is the kernel's boot id and PIDNamespace the pid namespace the
	// supervisor ran in: a pid and a start time mean nothing outside both.
	Boot         string `json:"boot,omitempty"`
	PIDNamespace string `json:"pid_namespace,omitempty"`
	// WorkDir is the program's working directory relative to the job
	// directory, slash-separated, when it was inside it (every tool action by
	// default; not an engine run from its game folder). Recovery then also
	// requires the running process's own working directory to BE that
	// directory in the store reading the record — a fact the kernel holds and
	// a restored copy cannot have, because the original inode stays allocated
	// while the process is in it.
	WorkDir string `json:"work_dir,omitempty"`
	// Supervisor is the Companion process that admitted, and then started, it.
	Supervisor ProcessIdentity `json:"supervisor"`
}

// RecoveryOutcome is what a recovery pass decided about one job. One token per
// row of the decision table, so a log, a record and a test read the same word.
type RecoveryOutcome string

const (
	// RecoveryOwnedOrphanStopped: this store launched it, its supervisor is
	// gone, and the program it started was still running — and was stopped.
	RecoveryOwnedOrphanStopped RecoveryOutcome = "owned_orphan_stopped"
	// RecoveryLiveOwnerRetained: the supervisor that launched it is still
	// running, so it is that supervisor's job whatever its heartbeat says.
	RecoveryLiveOwnerRetained RecoveryOutcome = "live_owner_retained"
	// RecoveryForeignStore: the record was written by another store — copied,
	// moved or restored here. Nothing is signalled.
	RecoveryForeignStore RecoveryOutcome = "foreign_store"
	// RecoveryForeignBoot: started on another machine, in another pid
	// namespace, or before this machine restarted. Nothing is signalled.
	RecoveryForeignBoot RecoveryOutcome = "foreign_boot"
	// RecoveryUnverifiable: ownership or identity could not be proved. Nothing
	// is signalled.
	RecoveryUnverifiable RecoveryOutcome = "unverifiable"
	// RecoveryAlreadyExited: this store's own job, and its program had already
	// gone when its supervisor was found gone.
	RecoveryAlreadyExited RecoveryOutcome = "already_exited"
	// RecoveryNoProcess: the job never started a program.
	RecoveryNoProcess RecoveryOutcome = "no_process"
)

// OwnSupervisorStopped reports whether the decision was about this store's
// own job whose supervisor is known to have gone — the only outcomes after
// which "the Companion stopped while it ran" is a true sentence. A copied,
// moved, foreign-boot or unverifiable record knows no such thing.
func (r *Recovery) OwnSupervisorStopped() bool {
	if r == nil {
		return false
	}
	switch r.Outcome {
	case RecoveryOwnedOrphanStopped, RecoveryAlreadyExited, RecoveryNoProcess:
		return true
	}
	return false
}

// Recovery is what a recovery pass decided, kept on the record it decided it
// about. Reason is a short token, never a path, an environment or a command.
type Recovery struct {
	Outcome RecoveryOutcome `json:"outcome"`
	Reason  string          `json:"reason,omitempty"`
	At      time.Time       `json:"at"`
	// Micros is how long the decision (and any signal) took.
	Micros int64 `json:"micros"`
	// Signalled is true only when a signal was sent.
	Signalled bool `json:"signalled,omitempty"`
}

// Job is the whole record of one supervised process.
type Job struct {
	SchemaVersion string  `json:"schema_version"`
	ID            string  `json:"id"`
	State         State   `json:"state"`
	Request       Request `json:"request"`

	// What was resolved. Recorded on the job rather than looked up later,
	// because the document on disk can change and the question this answers is
	// "what did this job run", not "what would it run now".
	ProfileID      string        `json:"profile_id,omitempty"`
	ProfileVersion string        `json:"profile_version,omitempty"`
	ProfileDigest  string        `json:"profile_digest,omitempty"`
	ProfileName    string        `json:"profile_name,omitempty"`
	ActionID       string        `json:"action_id,omitempty"`
	ActionTitle    string        `json:"action_title,omitempty"`
	Trust          profile.Trust `json:"trust,omitempty"`
	// SessionRole says what kind of thing this job is: a client, a game other
	// people can join, or a server with nobody at the keyboard.
	//
	// Recorded on the job because a list of running processes that did not
	// distinguish them would be a list in which a user cannot tell whether
	// their machine is currently reachable from the internet. Empty on a tool
	// job, which is not a session at all.
	SessionRole profile.SessionRole `json:"session_role,omitempty"`

	// Installs is LEGACY: the managed downloads a job recorded before
	// 2026-09-23, by cache digest. Read, because the store is decoded strictly
	// and an old record must keep loading; never written.
	Installs []string `json:"installs,omitempty"`

	Command *CommandPreview `json:"command,omitempty"`
	// CustomArgs are the argument tokens this machine's setup of the profile
	// appended to the declared command — already inside Command.Args, and
	// repeated here so a reader can see which words were the document's and
	// which were the user's own. Empty when none were set.
	CustomArgs []string `json:"custom_args,omitempty"`
	// SidecarLogs are the transcripts the action declares its tool writes
	// beside its outputs (a compiler's `.log`), resolved to where they appear
	// in the workspace. They are what the live output view reads while the
	// program runs, because a tool's own stdout may say nothing until it exits.
	SidecarLogs []SidecarLog `json:"sidecar_logs,omitempty"`
	Workspace   string       `json:"workspace,omitempty"`
	// ArtifactDir is where collected outputs were published.
	ArtifactDir string     `json:"artifact_dir,omitempty"`
	Artifacts   []Artifact `json:"artifacts,omitempty"`

	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	Stdout      StreamLog    `json:"stdout"`
	Stderr      StreamLog    `json:"stderr"`

	// ExitCode is nil until a process has exited. A job that failed before one
	// started has no exit code, and reporting 0 or -1 for that would be a
	// number that looks like the program's answer.
	ExitCode *int `json:"exit_code,omitempty"`
	// Error is why a job failed, in a sentence. Empty on success.
	Error string `json:"error,omitempty"`
	// FailureClass says what KIND of failure Error is, as one of the tokens in
	// internal/failure or a profile rule's own `class`. Empty on success, and
	// empty on a failure nothing classified — which is a fact about that
	// failure, not a class called "unknown".
	FailureClass string `json:"failure_class,omitempty"`
	// TimedOut and TimeoutSeconds record the bound and whether it was hit.
	TimedOut       bool `json:"timed_out,omitempty"`
	TimeoutSeconds int  `json:"timeout_seconds,omitempty"`

	CreatedAt  time.Time `json:"created_at"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`

	Owner Owner `json:"owner,omitempty"`
	// Process names the program this job started, precisely enough that
	// recovery can tell the tree a crashed Companion left behind from an
	// unrelated process that has since been given the same pid.
	Process ProcessIdentity `json:"process,omitempty"`
	// Launch is the provenance recovery checks before it signals anything. Nil
	// on a record from before 1.5, and on one nothing could launch.
	Launch *Launch `json:"launch,omitempty"`
	// Recovery is what the recovery pass that ended this job decided.
	Recovery *Recovery `json:"recovery,omitempty"`
	// Resources is the summary of what the sampler measured of a tool's
	// processes while it ran. Nil for an engine, and for a record from before.
	Resources *ResourceSummary `json:"resources,omitempty"`
	// History is every state this job has been in, with when and why.
	History []Event `json:"history,omitempty"`
}

// Event is one entry in a job's history.
type Event struct {
	State State     `json:"state"`
	At    time.Time `json:"at"`
	Note  string    `json:"note,omitempty"`
}

// Hosting reports a job that is serving other people: a listen server or a
// dedicated one. It is the question a user actually asks — "is my machine
// hosting a game right now" — and answering it from one place means no caller
// has to remember which of the three roles counts.
func (j *Job) Hosting() bool {
	return j.SessionRole == profile.SessionListen || j.SessionRole == profile.SessionDedicated
}

// Duration is how long the job took, or has taken so far.
func (j *Job) Duration() time.Duration {
	start := j.StartedAt
	if start.IsZero() {
		start = j.CreatedAt
	}
	end := j.FinishedAt
	if end.IsZero() {
		end = time.Now().UTC()
	}
	if end.Before(start) {
		return 0
	}
	return end.Sub(start)
}

// Succeeded reports the plain answer a script wants.
func (j *Job) Succeeded() bool { return j.State == Succeeded }

// Retryable reports whether Retry will accept this job. A job that is still the
// executor's responsibility is not: stopping it is Cancel's business.
func (j *Job) Retryable() bool { return j.State.Terminal() }

// Clone returns a deep copy. Every read path outside this package gets one, so
// a caller holding a job cannot mutate the store's own value.
func (j *Job) Clone() *Job {
	if j == nil {
		return nil
	}
	out := *j
	out.Request = j.Request.clone()
	if j.Command != nil {
		command := *j.Command
		command.Args = append([]string(nil), j.Command.Args...)
		command.Env = append([]EnvEntry(nil), j.Command.Env...)
		out.Command = &command
	}
	out.CustomArgs = append([]string(nil), j.CustomArgs...)
	out.SidecarLogs = append([]SidecarLog(nil), j.SidecarLogs...)
	out.Installs = append([]string(nil), j.Installs...)
	out.Artifacts = append([]Artifact(nil), j.Artifacts...)
	out.Diagnostics = append([]Diagnostic(nil), j.Diagnostics...)
	out.History = append([]Event(nil), j.History...)
	if j.ExitCode != nil {
		code := *j.ExitCode
		out.ExitCode = &code
	}
	if j.Launch != nil {
		launch := *j.Launch
		out.Launch = &launch
	}
	if j.Recovery != nil {
		recovery := *j.Recovery
		out.Recovery = &recovery
	}
	if j.Resources != nil {
		resources := *j.Resources
		out.Resources = &resources
	}
	return &out
}

func (r Request) clone() Request {
	out := r
	out.Inputs = copyMap(r.Inputs)
	out.Options = copyMap(r.Options)
	out.Runtime = copyMap(r.Runtime)
	out.Executables = copyMap(r.Executables)
	out.Roots = copyMap(r.Roots)
	return out
}

func copyMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// idPattern is what a job id may look like, and it is checked on every path
// that turns an id into a filename. A job id reaches the store as a path
// element and reaches the HTTP API as a URL segment; anything that is not this
// shape is refused before either.
var idPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$`)

// ValidID reports whether an id is one this package would have minted.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// NewID mints a job id: a UTC timestamp so a directory listing sorts by age,
// and six random bytes so two jobs submitted in the same second cannot collide.
func NewID(now time.Time) (string, error) {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", fmt.Errorf("job: minting an id: %w", err)
	}
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(suffix[:]), nil
}

// summarise is the one-line rendering the CLI's list uses.
func (j *Job) summarise() string {
	label := j.Request.Label
	if label == "" {
		label = strings.TrimSpace(j.ProfileID + " " + j.ActionID)
	}
	if label == "" {
		label = j.Request.ProfileID + " " + j.Request.ActionID
	}
	return label
}
