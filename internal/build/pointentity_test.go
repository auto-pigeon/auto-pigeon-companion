package build

// `NEW_1027` (auto-pigeon-editor #34): a map for `qbsp` that holds no point
// entity is refused where the build stages it, before any compiler job exists.
// The count is the real converter's `map-facts`; the compiler is the test
// binary's stand-in, so "no compiler" is a count of jobs and not a crash.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/converter"
	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
)

// realPointEntities is the production PointEntitiesFunc over the real converter.
func realPointEntities(ctx context.Context, path string) (int, error) {
	mapio, err := realMapio()
	if err != nil {
		return 0, err
	}
	return converter.PointEntities(ctx, converter.NewOverrideRunner(mapio), path)
}

// roleFixtures is the standard toolchain with the map input declared as role.
func roleFixtures(t *testing.T, role string) map[string][]byte {
	documents := standardFixtures(t)
	for name, document := range documents {
		documents[name] = bytes.ReplaceAll(document, []byte(`"test.map"`), []byte(`"`+role+`"`))
	}
	return documents
}

// jobsStarted is the spawn counter: every compiler a build starts is a job.
func jobsStarted(t *testing.T, h *harness) int {
	t.Helper()
	jobs, err := h.service.List()
	if err != nil {
		t.Fatal(err)
	}
	return len(jobs)
}

// argvShape is a build's commands with each absolute path reduced to its base.
func argvShape(manifest *Manifest) [][]string {
	var out [][]string
	for _, step := range manifest.Steps {
		if step.Command == nil {
			out = append(out, nil)
			continue
		}
		args := []string{}
		for _, arg := range step.Command.Args {
			if filepath.IsAbs(arg) {
				arg = "<path>/" + filepath.Base(arg)
			}
			args = append(args, arg)
		}
		out = append(out, args)
	}
	return out
}

const pointStart = "{\n\"classname\" \"info_player_start\"\n\"origin\" \"0 0 32\"\n}\n"

func TestAQbspMapWithNoPointEntityIsRefusedBeforeAnyCompiler(t *testing.T) {
	noPoint := testWorld("", testBox("sand")) + "{\n\"classname\" \"func_wall\"\n" + testBox("sand") + "}\n"
	for _, role := range []string{"q1.map.source", "q2.map.source"} {
		for origin, sources := range map[string]map[string]SourceRef{"local": nil, "auto-pigeon": fromAUB} {
			t.Run(role+"/"+origin, func(t *testing.T) {
				h := newHarness(t, roleFixtures(t, role))
				h.runner.options.PointEntities = realPointEntities
				source := h.sourceMap("room.map", noPoint)
				manifest, err := h.run(Request{PipelineID: "test.build.pipeline",
					Inputs: map[string]string{"source_map": source}, Sources: sources})
				if failure.Of(err) != failure.MapNoPointEntity || manifest == nil ||
					manifest.FailureClass != failure.MapNoPointEntity {
					t.Fatalf("not refused as a map with no point entity: %v %+v", err, manifest)
				}
				if !strings.Contains(err.Error(), "info_player_start") || !strings.Contains(err.Error(), "nothing was compiled") {
					t.Fatalf("the refusal names no remedy: %v", err)
				}
				for _, step := range manifest.Steps {
					if !step.Skipped || step.Command != nil || step.JobID != "" {
						t.Fatalf("a compiler step started: %+v", step)
					}
				}
				if started := jobsStarted(t, h); started != 0 {
					t.Fatalf("%d compiler jobs started for a refused map", started)
				}
				if original, _ := os.ReadFile(source); string(original) != noPoint {
					t.Fatal("the source map was written")
				}
			})
		}
	}
}

// With a point entity the build is the build it was: the same programs with the
// same argument vectors as with no check at all.
func TestAQbspMapWithAPointEntityBuildsAsBefore(t *testing.T) {
	room := testWorld("", testBox("sand")) + pointStart
	h := newHarness(t, roleFixtures(t, "q1.map.source"))
	request := Request{PipelineID: "test.build.pipeline",
		Inputs: map[string]string{"source_map": h.sourceMap("room.map", room)}}
	unchecked := h.mustRun(request)
	h.runner.options.PointEntities = realPointEntities
	checked := h.mustRun(request)
	if !reflect.DeepEqual(argvShape(unchecked), argvShape(checked)) {
		t.Fatalf("the check changed the commands:\n%q\n%q", argvShape(unchecked), argvShape(checked))
	}
	if started := jobsStarted(t, h); started != 6 {
		t.Fatalf("%d compiler jobs for two three-step builds", started)
	}
	staged, err := os.ReadFile(inputNamed(t, checked, "source_map").Path)
	if err != nil || string(staged) != room {
		t.Fatalf("the check changed the staged local map: %v\n%s", err, staged)
	}
}

// The rule is `qbsp`'s, and only a clean count of none refuses: a Quake III map,
// a map the reader cannot count and a converter that is not there all compile
// as they did.
func TestOnlyACountOfNoneForQbspRefuses(t *testing.T) {
	noPoint := testWorld("", testBox("sand"))
	for name, c := range map[string]struct {
		role, text string
		count      PointEntitiesFunc
	}{
		"a Quake III map":          {"q3.map.source", noPoint, realPointEntities},
		"a map the reader refuses": {"q1.map.source", noPoint + "{\n\"classname\"\n", realPointEntities},
		"no converter": {"q1.map.source", noPoint, func(context.Context, string) (int, error) {
			return 0, converter.ErrNoConverter
		}},
		"no check wired": {"q1.map.source", noPoint, nil},
		"a point entity at the origin": {"q1.map.source",
			noPoint + "{\n\"classname\" \"light\"\n\"origin\" \"0 0 0\"\n}\n", realPointEntities},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, roleFixtures(t, c.role))
			h.runner.options.PointEntities = c.count
			h.mustRun(Request{PipelineID: "test.build.pipeline",
				Inputs: map[string]string{"source_map": h.sourceMap("room.map", c.text)}})
			if started := jobsStarted(t, h); started != 3 {
				t.Fatalf("%d compiler jobs, want 3", started)
			}
		})
	}
}

// A cancelled build is cancelled, not a map that compiles unchecked.
func TestACancelledPointEntityCheckStartsNoCompiler(t *testing.T) {
	h := newHarness(t, roleFixtures(t, "q1.map.source"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.runner.options.PointEntities = func(context.Context, string) (int, error) {
		cancel()
		return 0, errors.New("killed")
	}
	_, err := h.runner.Run(ctx, Request{PipelineID: "test.build.pipeline",
		Inputs: map[string]string{"source_map": h.sourceMap("room.map", testWorld("", testBox("sand")))}})
	if !errors.Is(err, context.Canceled) || jobsStarted(t, h) != 0 {
		t.Fatalf("%v, %d jobs", err, jobsStarted(t, h))
	}
}
