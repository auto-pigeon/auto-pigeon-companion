package builtin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// Q2_008: what the two Quake II toolchain documents now say about the folders
// and the programs they are pointed at, and about a person's own tokens.

// q2BaseFolder is a base game folder as a Quake II install has it: a `pak0.pak`
// (here an empty file of that name — nothing of the game's) in `baseq2`, with
// spaces in every folder above it.
func q2BaseFolder(t *testing.T) (install, baseq2 string) {
	t.Helper()
	install = filepath.Join(t.TempDir(), "Quake II (retail)")
	baseq2 = filepath.Join(install, "baseq2")
	if err := os.MkdirAll(baseq2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseq2, "pak0.pak"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return install, baseq2
}

func q2Request(t *testing.T, game string, platform profile.Platform, action string) profile.Request {
	t.Helper()
	base := filepath.Join(t.TempDir(), "My Maps")
	work := filepath.Join(base, "build work", "input")
	inputs := map[string]map[string]string{
		"compile": {"source_map": filepath.Join(work, "level.map")},
		"vis":     {"bsp": filepath.Join(work, "level.bsp"), "prt": filepath.Join(work, "level.prt")},
		"light":   {"bsp": filepath.Join(work, "level.bsp"), "texinfo": filepath.Join(work, "level.texinfo.json")},
	}[action]
	return profile.Request{
		Platform: platform,
		Roots: map[string]string{
			profile.RootWorkspace:   filepath.Join(base, "build work"),
			profile.RootToolInstall: filepath.Join(base, "auto-pigeon ericw tools"),
			profile.RootGame:        game,
			profile.RootContent:     game,
		},
		Inputs: inputs,
	}
}

func TestTheQuake2BaseFolderIsTheOneThatHoldsTheGameNotTheOneAboveIt(t *testing.T) {
	install, baseq2 := q2BaseFolder(t)
	linux := profile.Platform{OS: "linux", Arch: "amd64"}
	for _, id := range []string{EricwAutoPigeonQ2} {
		entry, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"compile", "vis", "light"} {
			if _, err := profile.Resolve(entry.Profile, action, q2Request(t, baseq2, linux, action)); err != nil {
				t.Errorf("%s/%s against baseq2 itself: %v", id, action, err)
			}
			// Measured: qbsp handed the folder above exits 0 with the built-in
			// palette and no textures. Refused, by name, as game data.
			_, err := profile.Resolve(entry.Profile, action, q2Request(t, install, linux, action))
			if err == nil || failure.Of(err) != failure.GameDataMissing ||
				!strings.Contains(err.Error(), "pak0.pak or pics/colormap.pcx") || !strings.Contains(err.Error(), install) {
				t.Errorf("%s/%s against the folder above baseq2: %v (class %q)", id, action, err, failure.Of(err))
			}
		}
	}
}

func TestQuake2LightNeedsTheTexinfoTheCompileWrote(t *testing.T) {
	for _, id := range []string{EricwAutoPigeonQ2} {
		entry, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		light, _ := entry.Profile.ActionByID("light")
		required := false
		for _, input := range light.Inputs {
			if input.Name == "texinfo" {
				required = input.Required && input.StageWith == "bsp"
			}
		}
		if !required {
			t.Errorf("%s: light's texinfo is not a required input staged with the BSP — light then succeeds with default flags", id)
		}
	}
}

// C7: `-threads 4` is said through the stage's parameter, never added as a
// second switch; a switch the action does not pass is the person's own; and
// qbsp is handed nothing it was not written to take.
func TestAQuake2StageTokenNeverRepeatsASwitchTheActionManages(t *testing.T) {
	_, baseq2 := q2BaseFolder(t)
	entry, err := Find(EricwAutoPigeonQ2)
	if err != nil {
		t.Fatal(err)
	}
	linux := profile.Platform{OS: "linux", Arch: "amd64"}
	for _, action := range []string{"vis", "light"} {
		request := q2Request(t, baseq2, linux, action)
		request.ExtraArgs = []string{"-threads", "4"}
		_, err := profile.Resolve(entry.Profile, action, request)
		if err == nil || !strings.Contains(err.Error(), `parameter "Threads" (threads)`) && !strings.Contains(err.Error(), "(threads)") {
			t.Errorf("%s with -threads as a token of one's own: %v", action, err)
		}

		request = q2Request(t, baseq2, linux, action)
		request.Options = map[string]string{"threads": "4"}
		request.ExtraArgs = []string{"-nopercent"}
		invocation, err := profile.Resolve(entry.Profile, action, request)
		if err != nil {
			t.Fatalf("%s with threads=4 and -nopercent: %v", action, err)
		}
		args := invocation.Command.Args
		at := slices.Index(args, "-threads")
		if at < 0 || args[at+1] != "4" || slices.Index(args[at+1:], "-threads") >= 0 {
			t.Errorf("%s argv = %q, want -threads 4 exactly once", action, args)
		}
		if slices.Index(args, "-nopercent") < 0 || slices.Index(args, "-nopercent") > slices.Index(args, request.Inputs["bsp"]) {
			t.Errorf("%s argv = %q, want -nopercent before the BSP", action, args)
		}
		// NEW_329D: and never between `-logfile` and the log file it names
		if at := slices.Index(args, "-logfile"); at >= 0 && (at+1 >= len(args) || args[at+1] == "-nopercent") {
			t.Errorf("%s argv = %q, want -logfile followed by its own path", action, args)
		}
	}

	compile, err := profile.Resolve(entry.Profile, "compile", q2Request(t, baseq2, linux, "compile"))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(compile.Command.Args, "-threads") {
		t.Errorf("qbsp is given -threads, which this compile action does not declare: %q", compile.Command.Args)
	}

	for _, refused := range [][]string{{"-basedir", "/elsewhere"}, {"-nocolor"}, {"-level", "2"}, {"-fast"}} {
		request := q2Request(t, baseq2, linux, "vis")
		request.ExtraArgs = refused
		if _, err := profile.Resolve(entry.Profile, "vis", request); err == nil {
			t.Errorf("vis accepted %q as a token of one's own, and the action already passes it", refused)
		}
	}
	// A negative number is a value, not a switch.
	if err := profile.ManagedSwitchConflict(profile.Action{Executable: "vis", Args: []profile.Arg{{Value: "-1"}}}, []string{"-1"}); err != nil {
		t.Errorf("a negative number was read as a switch: %v", err)
	}
}

// C8: a folder with spaces in it, on a Windows-shaped binding, is one argument
// each, the program carries the platform's suffix, and nothing is joined into
// a command line.
func TestQuake2PathsWithSpacesStayOneArgumentOnAWindowsShapedBinding(t *testing.T) {
	_, baseq2 := q2BaseFolder(t)
	entry, err := Find(EricwAutoPigeonQ2)
	if err != nil {
		t.Fatal(err)
	}
	windows := profile.Platform{OS: "windows", Arch: "amd64"}
	request := q2Request(t, baseq2, windows, "compile")
	request.ExtraArgs = []string{"-path", `C:\Quake II mods\pak dir`}
	invocation, err := profile.Resolve(entry.Profile, "compile", request)
	if err != nil {
		t.Fatal(err)
	}
	args := invocation.Command.Args
	for _, flag := range []string{"-basedir", "-gamedir"} {
		at := slices.Index(args, flag)
		if at < 0 || args[at+1] != filepath.Clean(baseq2) {
			t.Errorf("argv = %q, want %s followed by %q as one element", args, flag, baseq2)
		}
	}
	at := slices.Index(args, "-path")
	if at < 0 || args[at+1] != `C:\Quake II mods\pak dir` {
		t.Errorf("argv = %q, want the token with spaces kept whole", args)
	}
	if !strings.HasSuffix(invocation.Command.Executable, "qbsp.exe") || !strings.Contains(invocation.Command.Executable, "auto-pigeon ericw tools") {
		t.Errorf("executable %q, want bin/qbsp.exe under the folder with spaces", invocation.Command.Executable)
	}
	if args[len(args)-2] != request.Inputs["source_map"] || !strings.HasSuffix(args[len(args)-1], "level.bsp") {
		t.Errorf("argv = %q, want the map then the BSP last", args)
	}
}

// `Q2_021`: the fork's light passes `-lmextents <value>` only when a stage sets
// it, right before the BSP, so a pipeline written for 1.4518 renders the same
// argv as before and a Yamagi pipeline gets the engine's float32 arithmetic. A
// value the option does not list is refused rather than handed to light.
func TestTheForkLightPassesLmextentsOnlyWhenAStageSetsIt(t *testing.T) {
	_, baseq2 := q2BaseFolder(t)
	entry, err := Find(EricwAutoPigeonQ2)
	if err != nil {
		t.Fatal(err)
	}
	linux := profile.Platform{OS: "linux", Arch: "amd64"}
	unset, err := profile.Resolve(entry.Profile, "light", q2Request(t, baseq2, linux, "light"))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(unset.Command.Args, "-lmextents") {
		t.Errorf("light without the option: argv = %q, want no -lmextents", unset.Command.Args)
	}
	request := q2Request(t, baseq2, linux, "light")
	request.Options = map[string]string{"lmextents": "float32"}
	set, err := profile.Resolve(entry.Profile, "light", request)
	if err != nil {
		t.Fatal(err)
	}
	args := set.Command.Args
	at := slices.Index(args, "-lmextents")
	if at < 0 || args[at+1] != "float32" || at+2 != slices.Index(args, request.Inputs["bsp"]) {
		t.Errorf("light with lmextents=float32: argv = %q, want -lmextents float32 just before the BSP", args)
	}
	if len(args) != len(unset.Command.Args)+2 {
		t.Errorf("light with lmextents=float32 changed more than the option: %q against %q", args, unset.Command.Args)
	}
	request = q2Request(t, baseq2, linux, "light")
	request.Options = map[string]string{"lmextents": "double"}
	if _, err := profile.Resolve(entry.Profile, "light", request); err == nil {
		t.Error("light with lmextents=double was accepted")
	}
	request = q2Request(t, baseq2, linux, "light")
	request.Options = map[string]string{"lmextents": "float32"}
	if _, err := profile.Resolve(retiredDocument(t, EricwAutoPigeonQ2), "light", request); err == nil {
		t.Error("the upstream alpha7 document accepted lmextents, which its light does not know")
	}
}

// `NEW_1070` (auto-pigeon-editor #45): what the Quake II compile action asks of
// qbsp about which copy of a texture wins, pinned as it is while the choice
// between the three proposals is open. qbsp's default searches loose files
// before archives across every root; Yamagi searches each directory's
// archives first, mod before base. No `-filepriority` value reproduces the
// engine (NEW_1041, measured), so nothing here claims the compiler and the
// engine agree: this test says only what the profile sends.
//
// A change to this argv is the decision's implementation, and belongs with the
// approved rule and its packaging test, not with a quiet edit.
func TestTheQuake2CompilePassesFilepriorityOnlyWhenAStageSetsIt(t *testing.T) {
	_, baseq2 := q2BaseFolder(t)
	entry, err := Find(EricwAutoPigeonQ2)
	if err != nil {
		t.Fatal(err)
	}
	linux := profile.Platform{OS: "linux", Arch: "amd64"}
	mod := filepath.Join(t.TempDir(), "mymod")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	request := func(options map[string]string) profile.Request {
		r := q2Request(t, baseq2, linux, "compile")
		r.Roots[profile.RootContent] = mod // a mod folder apart from the base game's
		r.Options = options
		return r
	}

	unset, err := profile.Resolve(entry.Profile, "compile", request(nil))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(unset.Command.Args, "-filepriority") {
		t.Errorf("compile without the option: argv = %q, want no -filepriority (qbsp's own default order)", unset.Command.Args)
	}
	// The two folders qbsp searches are the base game and the mod, in that
	// roles' own words, and they are different folders when the mod is.
	for flag, want := range map[string]string{"-basedir": baseq2, "-gamedir": mod} {
		at := slices.Index(unset.Command.Args, flag)
		if at < 0 || at+1 >= len(unset.Command.Args) || unset.Command.Args[at+1] != filepath.Clean(want) {
			t.Errorf("argv = %q, want %s followed by %q", unset.Command.Args, flag, want)
		}
	}

	for _, value := range []string{"loose", "archive"} {
		set, err := profile.Resolve(entry.Profile, "compile", request(map[string]string{"filepriority": value}))
		if err != nil {
			t.Fatalf("filepriority %s: %v", value, err)
		}
		args := set.Command.Args
		at := slices.Index(args, "-filepriority")
		if at < 0 || at+1 >= len(args) || args[at+1] != value {
			t.Fatalf("filepriority %s: argv = %q, want -filepriority %s", value, args, value)
		}
		// Right before the map and the BSP, as the option's place in the action.
		if at+1 != len(args)-3 {
			t.Errorf("filepriority %s: argv = %q, want the pair just before the map and the BSP", value, args)
		}
	}

	if _, err := profile.Resolve(entry.Profile, "compile", request(map[string]string{"filepriority": "pak-first"})); err == nil {
		t.Error("a search order the option does not list was handed to qbsp")
	}
}
