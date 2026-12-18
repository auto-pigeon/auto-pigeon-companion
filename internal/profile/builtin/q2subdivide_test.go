package builtin

import (
	"slices"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// NEW_1254 (AUCOM #13): the Quake II tool profile's "Texture subdivision"
// text said qbsp's Quake II target sets 496 "of its own accord". It does not.
// In the pinned ericw-tools source (qbsp/qbsp.cc), `subdivide` defaults to 240;
// the Quake II target raises it to 496 only when `software` is off and
// `-subdivide` was not given, and `-qbism` is what turns `software` off. So
// the profile's normal IBSP 38 build (`-q2bsp`) subdivides at 240 — measured as
// 224-texel strips (240 less the 16-texel border) on nine authored rooms in
// Q2_017A — and the Qbism build (`-qbism`) at 496.
//
// The profile passes neither number: it adds `-subdivide` only when the person
// sets one, so the value qbsp uses is the compiler's own, and the text is the
// only place the person is told which that is. This test pins the text to the
// flags the two formats actually resolve to.

// q2CompileArgs returns a function that resolves the compile action with the
// given options against ONE set of folders, so two resolutions differ only in
// the options and never in a per-call temporary path.
func q2CompileArgs(t *testing.T) func(options map[string]string) []string {
	t.Helper()
	entry, err := Find(EricwAutoPigeonQ2)
	if err != nil {
		t.Fatal(err)
	}
	_, baseq2 := q2BaseFolder(t)
	request := q2Request(t, baseq2, profile.Platform{OS: "linux", Arch: "amd64"}, "compile")
	return func(options map[string]string) []string {
		request.Options = options
		invocation, err := profile.Resolve(entry.Profile, "compile", request)
		if err != nil {
			t.Fatalf("resolving compile with %v: %v", options, err)
		}
		return invocation.Command.Args
	}
}

func optionDescription(t *testing.T, id, action, option string) string {
	t.Helper()
	entry, err := Find(id)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := entry.Profile.ActionByID(action)
	if !ok {
		t.Fatalf("%s has no %s action", id, action)
	}
	for _, o := range a.Options {
		if o.Name == option {
			return o.Description
		}
	}
	t.Fatalf("%s/%s has no %s option", id, action, option)
	return ""
}

func TestQuake2SubdivisionHelpMatchesWhatEachBSPFormatDoes(t *testing.T) {
	help := optionDescription(t, EricwAutoPigeonQ2, "compile", "subdivide")

	if strings.Contains(help, "of its own accord") {
		t.Errorf("the help still says qbsp's Quake II target picks 496 of its own accord: %q", help)
	}

	// One clause per format, so a number is read against the format it is
	// said of and not against the whole paragraph.
	clauses := strings.FieldsFunc(help, func(r rune) bool { return r == '.' || r == ';' })
	var ibsp, qbism string
	for _, clause := range clauses {
		switch {
		case strings.Contains(clause, "IBSP"):
			ibsp = clause
		case strings.Contains(clause, "Qbism"):
			qbism = clause
		}
	}
	if !strings.Contains(ibsp, "240") || strings.Contains(ibsp, "496") {
		t.Errorf("the clause for the normal Quake II (IBSP) format must give 240 and not 496: %q (help: %q)", ibsp, help)
	}
	if !strings.Contains(qbism, "496") || strings.Contains(qbism, "240") {
		t.Errorf("the clause for the Qbism format must give 496 and not 240: %q (help: %q)", qbism, help)
	}
	// What a person can do with the field is still said: set a value to
	// override either default, and 0 turns subdivision off.
	for _, want := range []string{"overrides", "0 disables subdivision"} {
		if !strings.Contains(help, want) {
			t.Errorf("the help no longer says %q: %q", want, help)
		}
	}
}

func TestQuake2SubdivisionHelpAgreesWithTheFlagsEachFormatResolvesTo(t *testing.T) {
	flagsOf := q2CompileArgs(t)
	has := func(args []string, flag string) bool { return slices.Contains(args, flag) }

	normal := flagsOf(map[string]string{"format": "q2bsp"})
	qbism := flagsOf(map[string]string{"format": "qbism"})

	// Each format is launched with its own flag, and neither passes
	// `-subdivide`: the number is qbsp's own, which is exactly why the help
	// has to state it.
	if !has(normal, "-q2bsp") || has(normal, "-qbism") {
		t.Errorf("the normal format must launch with -q2bsp only: %v", normal)
	}
	if !has(qbism, "-qbism") || has(qbism, "-q2bsp") {
		t.Errorf("the Qbism format must launch with -qbism only: %v", qbism)
	}
	for name, args := range map[string][]string{"normal": normal, "qbism": qbism} {
		for _, flag := range []string{"-subdivide", "-software", "-nosoftware", "-nosubdivide"} {
			if has(args, flag) {
				t.Errorf("%s format passes %s by itself, so the compiler's default is no longer what applies: %v", name, flag, args)
			}
		}
	}

	// The formats differ in the format flag and nothing else, so the help's
	// two numbers are a statement about that flag.
	strip := func(args []string) []string {
		out := make([]string, 0, len(args))
		for _, a := range args {
			if a != "-q2bsp" && a != "-qbism" {
				out = append(out, a)
			}
		}
		return out
	}
	if !slices.Equal(strip(normal), strip(qbism)) {
		t.Errorf("the two formats resolve to different flags beyond the format flag:\n  normal: %v\n  qbism:  %v", normal, qbism)
	}

	// An explicit value is passed for both formats and replaces the default
	// the help names; the format flag is unchanged by it.
	for format, args := range map[string][]string{"q2bsp": normal, "qbism": qbism} {
		set := flagsOf(map[string]string{"format": format, "subdivide": "300"})
		at := slices.Index(set, "-subdivide")
		if at < 0 || at+1 >= len(set) || set[at+1] != "300" {
			t.Errorf("%s with subdivide=300 must pass -subdivide 300: %v", format, set)
		}
		if !slices.Equal(withoutPair(set, "-subdivide"), args) {
			t.Errorf("%s: setting subdivide changed more than the subdivide pair:\n  set:  %v\n  base: %v", format, set, args)
		}
		zero := flagsOf(map[string]string{"format": format, "subdivide": "0"})
		if at := slices.Index(zero, "-subdivide"); at < 0 || zero[at+1] != "0" {
			t.Errorf("%s with subdivide=0 must pass -subdivide 0 (disable): %v", format, zero)
		}
	}
}

func withoutPair(args []string, flag string) []string {
	at := slices.Index(args, flag)
	if at < 0 || at+1 >= len(args) {
		return args
	}
	return append(slices.Clone(args[:at]), args[at+2:]...)
}

// The Quake I profile keeps its own sentence: its qbsp default is 240 and that
// text was never wrong. The Quake II correction is the Quake II profile's own.
func TestTheQuake1SubdivisionHelpIsUnchanged(t *testing.T) {
	help := optionDescription(t, EricwAutoPigeonQ1, "compile", "subdivide")
	if want := "qbsp's default is 240. Leave it unset to use it."; !strings.Contains(help, want) {
		t.Errorf("the Quake I subdivision help changed: %q", help)
	}
	if strings.Contains(help, "496") {
		t.Errorf("Quake I has no 496 target: %q", help)
	}
}
