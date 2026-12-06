package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/compat"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/managedtools"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// Why a launch will not work, said before anything is started.
//
// The executor already refuses everything here, correctly and for the right
// reasons. What it cannot do is say it *first*: by the time it refuses, a job
// exists, and the user is reading a failed record instead of a sentence about
// their machine. These checks run before submission so the answer to "why can I
// not press play" arrives before the button does anything.
//
// Every one of them is derived from the document. Nothing in this file knows
// that Quake's data lives in `id1` — the engine profile's content layouts say
// so, and a profile for something else says something else.

// Fault classifies a problem, so a caller can react to a kind rather than to a
// sentence.
type Fault string

const (
	// FaultStaleBinding: the document changed since the user approved it, so
	// the approval no longer covers it. Not reported for a built-in document,
	// which runs without an approval (see [Checker.Check]).
	FaultStaleBinding Fault = "stale_binding"
	// FaultNotAuthorized: nothing has been granted for this document.
	FaultNotAuthorized Fault = "not_authorized"
	// FaultUnknownAction: the profile has no such action.
	FaultUnknownAction Fault = "unknown_action"
	// FaultUnsupportedPlatform: it has the action, and not here.
	FaultUnsupportedPlatform Fault = "unsupported_platform"
	// FaultMissingEngine: the executable the binding names is not there.
	FaultMissingEngine Fault = "missing_engine"
	// FaultMissingGameData: the game root has no game in it.
	FaultMissingGameData Fault = "missing_game_data"
	// FaultUnboundRoot: a root the action needs has no path on this machine.
	FaultUnboundRoot Fault = "unbound_root"
	// FaultMissingRoot: it has a path, and the path is not there.
	FaultMissingRoot Fault = "missing_root"
	// FaultToolIncompatible: the program is there and said what it is, and it
	// is not what the profile was written for (NEW_323D, internal/compat).
	FaultToolIncompatible Fault = "tool_incompatible"
	// FaultToolUnusable: the file is there and cannot be run here.
	FaultToolUnusable Fault = "tool_unusable"
	// FaultToolUnverified: nothing has established what the program is — it
	// has not been asked since it was chosen or changed, or gave no answer.
	FaultToolUnverified Fault = "tool_unverified"
)

// Problem is one reason a launch will not work.
type Problem struct {
	Fault Fault `json:"fault"`
	// Summary says what is wrong, in one sentence, about this machine.
	Summary string `json:"summary"`
	// Fix says what to do about it. Every problem has one; a problem a user
	// cannot act on is a problem that should not have been reported to them.
	Fix string `json:"fix"`
	// Stale says the folder this problem is about was recorded for an EARLIER
	// version of the document (the binding's digest is not the document's now),
	// and this version does not accept it or needs one the earlier setup never
	// chose (NEW_1012, issue #3). It is set only on a root's problem, and never
	// on a folder that was never chosen at all: "it changed under you" and "you
	// have not done this yet" are different things to tell a person.
	Stale bool `json:"stale,omitempty"`
}

func (p Problem) Error() string { return p.Summary + " " + p.Fix }

// Problems is an ordered list of them.
type Problems []Problem

// Error renders every problem, one per line, because a user repairing a setup
// wants the list and not the first item on it.
func (p Problems) Error() string {
	lines := make([]string, 0, len(p))
	for _, problem := range p {
		lines = append(lines, problem.Summary+" "+problem.Fix)
	}
	return strings.Join(lines, "\n")
}

// ErrorOrNil is nil when there is nothing wrong.
func (p Problems) ErrorOrNil() error {
	if len(p) == 0 {
		return nil
	}
	return p
}

// Has reports whether a particular fault is among them.
func (p Problems) Has(fault Fault) bool {
	for _, problem := range p {
		if problem.Fault == fault {
			return true
		}
	}
	return false
}

// Checker answers "would this launch work" against one machine.
type Checker struct {
	// Platform is the machine being checked for.
	Platform profile.Platform
	// Stat and ReadDir reach the filesystem. Nil means the real one.
	Stat    func(string) (fs.FileInfo, error)
	ReadDir func(string) ([]os.DirEntry, error)
}

func (c Checker) stat(path string) (fs.FileInfo, error) {
	if c.Stat != nil {
		return c.Stat(path)
	}
	return os.Stat(path)
}

func (c Checker) readDir(path string) ([]os.DirEntry, error) {
	if c.ReadDir != nil {
		return c.ReadDir(path)
	}
	return os.ReadDir(path)
}

// Check reports everything that would stop one action of one profile from
// running on this machine, in the order a person would fix them.
//
// trust and digest come from the catalog entry, not from the binding, because
// that is what the executor authorizes against: a binding records what a user
// approved, and who vouches for the document is a property of where the
// document came from. Passing them in rather than recomputing them is what
// stops this answer and the executor's from differing.
func (c Checker) Check(document profile.Profile, trust profile.Trust, digest string, local binding.LocalBinding, actionID string) Problems {
	var problems Problems
	meta := document.Metadata()

	// A binding written against another version of the document is a problem
	// only where the approval depends on the document: a grant covers one exact
	// digest, so a changed document the user approved in an older form needs
	// approving again, and says so by name. A built-in document needs no grant —
	// installing the program was the decision — and the executor runs it with
	// the paths recorded here whatever digest they were recorded against,
	// because where the engine and the game are is a fact about this machine,
	// not about the document (see the bind handlers, which keep the paths across
	// an upgrade for exactly that reason). Reporting that as "needs setup" made
	// Build & Run say an engine was not ready while Profiles and the executor
	// both said it was (NEW_265, vkQuake). The paths themselves are still
	// checked below, so a missing program is still named.
	stale := local.ProfileDigest != "" && digest != "" && local.ProfileDigest != digest
	if err := profile.Authorize(document, trust, digest, local.Grant); err != nil {
		if stale {
			problems = append(problems, Problem{
				Fault: FaultStaleBinding,
				Summary: fmt.Sprintf("Nothing has been approved for %s as it is now: it changed since you approved it (the approval was for %s and the document here is %s).",
					meta.Name, short(local.ProfileDigest), short(digest)),
				Fix: "Look at what changed with `companion toolchain diff`, then approve it again; a grant covers the exact document it was given.",
			})
		} else {
			problems = append(problems, Problem{
				Fault:   FaultNotAuthorized,
				Summary: fmt.Sprintf("Nothing has been approved for %s on this machine: %v.", meta.Name, err),
				Fix:     "Read what it asks for with `companion toolchain show`, then approve it.",
			})
		}
	}

	action, found := document.ActionByID(actionID)
	if !found {
		offered := make([]string, 0, len(document.ActionList()))
		for _, candidate := range document.ActionList() {
			offered = append(offered, candidate.ID)
		}
		sort.Strings(offered)
		summary := fmt.Sprintf("%s has no %q action.", meta.Name, actionID)
		fix := "This engine offers: " + strings.Join(offered, ", ") + "."
		if len(offered) == 0 {
			fix = "This document declares no actions at all."
		} else if isEngineAction(actionID) {
			// The interesting case, and the one worth spelling out: the action
			// is a real engine action and this engine does not do it. A profile
			// says so by leaving it out, so "not declared" means "this engine
			// cannot", not "somebody forgot".
			fix = fmt.Sprintf("An engine profile leaves out what its engine does not do, so %s is not something %s does. It offers: %s.",
				actionID, meta.Name, strings.Join(offered, ", "))
		}
		problems = append(problems, Problem{Fault: FaultUnknownAction, Summary: summary, Fix: fix})
		return problems
	}

	problems = append(problems, c.platformProblems(document, action)...)
	missing := c.engineProblems(document, action, local)
	problems = append(problems, missing...)
	if len(missing) == 0 {
		problems = append(problems, c.compatibilityProblems(document, action, local, len(problems) == 0)...)
	}
	// An engine has no probe — asking one what it is opens a window — so its
	// program is read for the computer it was built for, and what it loads
	// besides itself is looked for (Q2_009).
	if program := c.programPath(document, action, local); len(missing) == 0 && program != "" &&
		document.Metadata().Kind == profile.KindEngine {
		unusable := c.formatProblems(document, action, program)
		problems = append(problems, unusable...)
		if len(unusable) == 0 {
			problems = append(problems, c.nativeProblems(document, action, local, program)...)
		}
	}
	earlier := ""
	if stale {
		earlier = local.ProfileDigest
	}
	problems = append(problems, c.rootProblems(document, action, local, earlier)...)
	return problems
}

func isEngineAction(id string) bool {
	for _, candidate := range profile.EngineActions {
		if candidate == id {
			return true
		}
	}
	return false
}

func (c Checker) platformProblems(document profile.Profile, action profile.Action) Problems {
	var problems Problems
	if supporter, ok := document.(interface {
		SupportFor(profile.Platform) (profile.Support, string)
	}); ok {
		if status, note := supporter.SupportFor(c.Platform); status == profile.Unsupported {
			problems = append(problems, Problem{
				Fault:   FaultUnsupportedPlatform,
				Summary: fmt.Sprintf("%s does not run on %s: %s.", document.Metadata().Name, c.Platform, strings.TrimSuffix(note, ".")),
				Fix:     "Use an engine whose profile declares this platform; `companion engine list` marks each one.",
			})
		}
	}
	if len(action.Platforms) == 0 {
		return problems
	}
	for _, candidate := range action.Platforms {
		if candidate == c.Platform {
			return problems
		}
	}
	offered := make([]string, 0, len(action.Platforms))
	for _, candidate := range action.Platforms {
		offered = append(offered, candidate.String())
	}
	sort.Strings(offered)
	return append(problems, Problem{
		Fault:   FaultUnsupportedPlatform,
		Summary: fmt.Sprintf("%s offers %q on %s, and not on %s.", document.Metadata().Name, action.ID, strings.Join(offered, ", "), c.Platform),
		Fix:     "Run it on one of those, or use an engine that declares this action here.",
	})
}

// engineProblems checks that the program the binding names is where it says.
func (c Checker) engineProblems(document profile.Profile, action profile.Action, local binding.LocalBinding) Problems {
	path, ok := local.Executables[action.Executable]
	if !ok || path == "" {
		root := local.Roots[profile.RootToolInstall]
		if root == "" {
			return Problems{{
				Fault:   FaultMissingEngine,
				Summary: fmt.Sprintf("Nothing on this machine says where %s's %q executable is.", document.Metadata().Name, action.Executable),
				Fix:     bindFix(document, false, "Point the Companion at the engine you have: `companion engine bind "+document.Metadata().ID+" --engine <path to the executable>`."),
			}}
		}
		file := executableFile(document, action.Executable)
		if file == "" {
			return nil
		}
		rendered := strings.ReplaceAll(file, "{platform.exe_suffix}", c.Platform.ExeSuffix())
		path = filepath.Join(root, filepath.FromSlash(rendered))
	}
	info, err := c.stat(path)
	switch {
	case err != nil:
		return Problems{{
			Fault:   FaultMissingEngine,
			Summary: fmt.Sprintf("The %s recorded for %s is not there: %s.", recordedNoun(document, action), document.Metadata().Name, path),
			Fix:     bindFix(document, true, "It was moved, renamed or uninstalled. Bind it again with `companion engine bind "+document.Metadata().ID+" --engine <path>`."),
		}}
	case info.IsDir():
		return Problems{{
			Fault:   FaultMissingEngine,
			Summary: fmt.Sprintf("The %s recorded for %s is a directory, not a program: %s.", recordedNoun(document, action), document.Metadata().Name, path),
			Fix:     "Name the executable inside it.",
		}}
	}
	return nil
}

// compatibilityProblems reports a program that is where the binding says and
// is not what the profile requires (NEW_323D).
//
// It starts nothing. It reads the answer the executor recorded when the
// program was last asked ([binding.ExecutableFact]) and believes it only for
// the file as it is now — same path, same size, same modification time — and
// for the requirement the document makes now. Anything else is "not asked",
// which is a problem of its own and not a guess either way: a page that called
// a replaced vis compatible because the old one was would be the stale badge
// this exists to remove. The executor's own check, before it starts anything,
// reads the file's SHA-256 and does not rely on this one.
//
// askable is false while something else already stops the action — an
// approval that is missing, most of all. A program nothing has approved cannot
// be asked, so "not asked yet" is left unsaid there; an answer that IS on
// record is still reported.
func (c Checker) compatibilityProblems(document profile.Profile, action profile.Action, local binding.LocalBinding, askable bool) Problems {
	_, requirement, required := compat.Requirement(document, action)
	if !required {
		return nil
	}
	path := local.Executables[action.Executable]
	if path == "" {
		return nil
	}
	info, err := c.stat(path)
	if err != nil {
		return nil
	}
	var fact *binding.ExecutableFact
	if recorded, found := local.Compatibility[action.Executable]; found &&
		recorded.Describes(path, info.Size(), info.ModTime().UTC(), requirement) {
		fact = &recorded
	}
	if fact == nil && !askable {
		return nil
	}
	finding := compat.Judge(document, action.Executable, path, fact)
	if finding == nil {
		return nil
	}
	if local.Acquisition == profile.AcquireManagedOfficial && finding.Kind != compat.Unverified {
		// The Companion's own installation: the remedy is its own verified
		// update, never "choose another folder" (NEW_508C; #36 for the same
		// trap on folders). The Companion also replaces such an installation
		// by itself once it has checked the releases.
		finding.Fix = ManagedUpdateFix
	}
	return Problems{{Fault: Fault(finding.Kind), Summary: finding.Summary, Fix: finding.Fix}}
}

// recordedNoun and bindFix keep the engine wording for engines. A build tool's
// program is not an engine and is not bound by `engine bind` (NEW_310: a
// missing qbsp read "The engine recorded for … is not there"). `again` is
// whether a path was ever recorded: a person who never chose one was told to
// "choose it again" (NEW_345).
func recordedNoun(document profile.Profile, action profile.Action) string {
	if document.Metadata().Kind == profile.KindTool {
		return fmt.Sprintf("program %q", action.Executable)
	}
	return "engine"
}

func bindFix(document profile.Profile, again bool, engineFix string) string {
	if document.Metadata().Kind == profile.KindTool {
		choose := "Choose where it is"
		if again {
			choose = "Choose it again"
		}
		fix := choose + " under \"Where these programs are on this machine\" in Profiles."
		// Issue #36: the command this used to name, `acquire resolve <its
		// profile file> --mode user_path …`, cannot be followed for a built-in
		// tool (it has no file) and would replace a managed install. A tool a
		// managed toolchain serves names the command that binds it back to the
		// Companion's own installation, by its real id; any other tool is set
		// where its programs are, which is the action above.
		if tool, managed := managedtools.ForProfile(document.Metadata().ID); managed {
			fix += fmt.Sprintf(" Or use the %s the Companion installs: press Install beside it in Profiles if it is"+
				" not installed yet, then run `companion tools use-managed %s`.", tool.Title, document.Metadata().ID)
		}
		return fix
	}
	return engineFix
}

// rootFix is bindFix for a folder (Q2_008): a build tool's folders are set
// where its programs are, and `engine bind` refuses a tool's id — found while
// running the README's Quake II example, where every folder problem of a
// toolchain named that command.
func rootFix(document profile.Profile, role, engineFix string) string {
	if document.Metadata().Kind == profile.KindTool {
		// By the profile's own id, and touching only the folder (issue #36):
		// the earlier hint named `acquire resolve <its profile file> --mode
		// user_path …`, which a built-in tool has no file for and which would
		// replace programs the Companion installed itself.
		return "Set it under \"Where these programs are on this machine\" in Profiles, or run `companion acquire roots " +
			document.Metadata().ID + " --root " + role + "=<path>`."
	}
	return engineFix
}

// capitalize starts a sentence fragment with a capital letter.
func capitalize(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func executableFile(document profile.Profile, name string) string {
	engine, ok := document.(*profile.EngineProfile)
	if !ok {
		return ""
	}
	for _, candidate := range engine.Executables {
		if candidate.Name == name {
			return candidate.File
		}
	}
	return ""
}

// rootProblems checks every root the action declares, and treats the game root
// specially: an empty directory is a configured root and still not a game.
//
// earlier is the digest the binding was recorded for when it is not the
// document's own now, and "" otherwise. A folder problem on such a binding says
// the profile changed since the folder was chosen (NEW_1012, issue #3); the
// problem of a folder that was never chosen at all is said as it always was.
func (c Checker) rootProblems(document profile.Profile, action profile.Action, local binding.LocalBinding, earlier string) Problems {
	var problems Problems
	changed := func(role string) string {
		return fmt.Sprintf("%s changed since you set it up, so the %s recorded for the earlier version needs choosing again. ",
			document.Metadata().Name, phrase(role))
	}
	for _, ref := range action.Roots {
		if ref.Role == profile.RootWorkspace {
			continue // created per job; it never exists in advance.
		}
		path := local.Roots[ref.Role]
		if path == "" && ref.Optional {
			continue
		}
		if path == "" {
			problem := Problem{
				Fault:   FaultUnboundRoot,
				Summary: fmt.Sprintf("%q needs the %s, and nothing on this machine says where that is.", action.Title, phrase(ref.Role)),
				Fix:     rootFix(document, ref.Role, "Set it: `companion engine bind "+document.Metadata().ID+" "+flagFor(ref.Role)+"`."),
			}
			if earlier != "" {
				problem.Stale = true
				problem.Summary = fmt.Sprintf("%q needs the %s. %s changed since you set it up, and the setup recorded for the earlier version never chose one.",
					action.Title, phrase(ref.Role), document.Metadata().Name)
			}
			problems = append(problems, problem)
			continue
		}
		if info, err := c.stat(path); err != nil || !info.IsDir() {
			problem := Problem{
				Fault:   FaultMissingRoot,
				Summary: fmt.Sprintf("The %s recorded for %s is not a directory: %s.", phrase(ref.Role), document.Metadata().Name, path),
				Fix:     rootFix(document, ref.Role, "It was moved or removed. Set it again with `companion engine bind`."),
			}
			if earlier != "" {
				problem.Stale = true
				problem.Summary = changed(ref.Role) + problem.Summary
			}
			problems = append(problems, problem)
			continue
		}
		if _, holds := ref.Holds(path, func(p string) error { _, err := c.stat(p); return err }); !holds {
			// The document names what the folder must hold (Q2_008), because
			// the program itself does not refuse the wrong one: Quake II's
			// qbsp handed the folder above baseq2 exits 0 with no textures.
			problem := Problem{
				Fault: FaultMissingGameData,
				Summary: fmt.Sprintf("The %s recorded for %s holds no %s, so it is not the folder %q reads: %s.",
					phrase(ref.Role), document.Metadata().Name, ref.HoldsText(), action.Title, path),
				Fix: capitalize(ref.HoldsChoice()) + ". " +
					rootFix(document, ref.Role, "Set it with `companion engine bind "+document.Metadata().ID+" "+flagFor(ref.Role)+"`."),
			}
			if earlier != "" {
				problem.Stale = true
				problem.Summary = changed(ref.Role) + problem.Summary
			}
			problems = append(problems, problem)
			continue
		}
		if ref.Role == profile.RootGame {
			problems = append(problems, c.gameDataProblems(document, path)...)
		}
	}
	return problems
}

// gameDataProblems checks that a game root has a game in it.
//
// What counts as "a game" comes from the document: an engine profile's content
// layouts name the directory the base game lives in, and this looks for that.
// The Companion never obtains that data — it is a commercial release, it is not
// redistributable, and the only honest thing a program can do about a missing
// copy is say which directory it looked in.
func (c Checker) gameDataProblems(document profile.Profile, root string) Problems {
	engine, ok := document.(*profile.EngineProfile)
	if !ok {
		return nil
	}
	// Deduplicated: a profile normally declares the same base directory twice —
	// once for loose files and once for the PAK in it — and "there is no id1 or
	// id1 directory" is not a sentence anybody should be shown.
	var wanted []string
	seen := map[string]bool{}
	for _, layout := range engine.ContentLayouts {
		if layout.Root == profile.RootGame && layout.Path != "" && !seen[layout.Path] {
			seen[layout.Path] = true
			wanted = append(wanted, layout.Path)
		}
	}
	if len(wanted) == 0 {
		return nil
	}

	var misspelled []string
	for _, want := range wanted {
		exact := filepath.Join(root, filepath.FromSlash(want))
		if info, err := c.stat(exact); err == nil && info.IsDir() {
			if empty, err := c.isEmpty(exact); err == nil && empty {
				return Problems{{
					Fault:   FaultMissingGameData,
					Summary: fmt.Sprintf("%s is there and empty, so there is no game in %s.", want, root),
					Fix:     "Point the game root at your own installed copy of the game. The Companion never downloads or copies game data.",
				}}
			}
			return nil
		}
		// A case-only mismatch is the failure that looks like nothing at all:
		// the directory is visibly present, the engine finds no game, and no
		// message anybody has read mentions capital letters.
		for _, entry := range c.entriesLike(root, want) {
			misspelled = append(misspelled, entry)
		}
	}
	if len(misspelled) > 0 {
		return Problems{{
			Fault: FaultMissingGameData,
			Summary: fmt.Sprintf("%s has %s in it, and the engine looks for %s.",
				root, strings.Join(misspelled, ", "), strings.Join(wanted, " or ")),
			Fix: "On a case-sensitive filesystem those are different directories. Rename it, or point the game root somewhere the spelling matches.",
		}}
	}
	return Problems{{
		Fault:   FaultMissingGameData,
		Summary: fmt.Sprintf("There is no %s directory in %s, so it is not an installed game.", strings.Join(wanted, " or "), root),
		Fix:     "Point the game root at your own installed copy — `companion engine detect` lists the likely places. The Companion never downloads or copies game data.",
	}}
}

func (c Checker) isEmpty(dir string) (bool, error) {
	entries, err := c.readDir(dir)
	if err != nil {
		return false, err
	}
	return len(entries) == 0, nil
}

func (c Checker) entriesLike(dir, want string) []string {
	entries, err := c.readDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if entry.Name() != want && strings.EqualFold(entry.Name(), want) {
			out = append(out, entry.Name())
		}
	}
	sort.Strings(out)
	return out
}

// phrase names a root the way a user would.
func phrase(role string) string {
	switch role {
	case profile.RootGame:
		return "installed game folder"
	case profile.RootContent:
		return "project folder"
	case profile.RootToolInstall:
		return "engine folder"
	case profile.RootProject:
		return "map project folder"
	}
	return role
}

// flagFor is how `companion engine bind` is told where a root is.
//
// The two roles an engine normally needs have a flag of their own; everything
// else goes through the general `--root role=path`, which exists so that a
// user-authored profile declaring a root this build's flags do not name is
// still bindable. A Fix line naming a flag that does not exist would be worse
// than no Fix line.
func flagFor(role string) string {
	switch role {
	case profile.RootGame:
		return "--game-root <path>"
	case profile.RootContent:
		return "--content-root <path>"
	}
	return "--root " + role + "=<path>"
}

func short(digest string) string {
	if len(digest) > 19 {
		return digest[:19] + "…"
	}
	return digest
}

// ManagedUpdateFix is the remedy for a program of the Companion's own managed
// installation that cannot be built with.
const ManagedUpdateFix = "This is the installation the Companion manages: press Update at the bottom left of the Companion " +
	"(or run `companion tools update`) to install the newest verified release. Programs you chose yourself are not replaced."
