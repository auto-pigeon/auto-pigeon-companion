package build

// `NEW_1027` (auto-pigeon-editor #50): the three record classes of `NEW_349` as
// one table at the launch boundary, with the number of compiler jobs each row
// started. The values are ordinary synthetic text naming files that do not
// exist, and the compiler is the test binary's stand-in. Each row is built
// twice: as a map from Auto-Pigeon, and as the user's own file.

import (
	"os"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
)

func TestTheThreeRecordClassesAtTheLaunchBoundary(t *testing.T) {
	external := "{\n\"classname\" \"misc_external_map\"\n\"_external_map\" \"nothere/prefab.map\"\n}\n"
	for _, row := range []struct {
		name, text string
		// refused is the class the Auto-Pigeon build is refused with; empty
		// means it compiles the canonical copy, which holds has and not gone.
		refused   string
		has, gone string
	}{
		{name: "brace: an entity after a fence texture", refused: failure.MapExternalFile,
			text: testWorld("", testBox("{fence")) + external},
		{name: "brace: a fence texture and a comment", has: " {fence ", gone: "// note",
			text: "// note\n" + testWorld("", testBox("{fence"))},
		{name: "texture token: a drive path", refused: failure.MapRefused,
			text: testWorld("", testBox(`C:\nothere\tile`))},
		{name: "texture token: a climbing name", refused: failure.MapRefused,
			text: testWorld("", testBox("../nothere/tile"))},
		{name: "key: a compiler file setting", refused: failure.MapRefused,
			text: testWorld("\"_radlights\" \"nothere.rad\"\n", testBox("sand"))},
		{name: "key: a WAD entry with folders", has: `"wad" "tiles.wad"`, gone: "nothere",
			text: testWorld(`"wad" "..\nothere\tiles.wad"`+"\n", testBox("sand"))},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newHarness(t, standardFixtures(t))
			source := h.sourceMap("room.map", row.text)
			request := Request{PipelineID: "test.build.pipeline", Inputs: map[string]string{"source_map": source}}

			request.Sources = fromAUB
			manifest, err := h.run(request)
			fromAccount := jobsStarted(t, h)
			if row.refused != "" {
				if failure.Of(err) != row.refused || fromAccount != 0 {
					t.Fatalf("want %s and no compiler, got %v and %d jobs", row.refused, err, fromAccount)
				}
			} else {
				if err != nil || fromAccount != 3 {
					t.Fatalf("want a build of the canonical copy, got %v and %d jobs", err, fromAccount)
				}
				copied, err := os.ReadFile(inputNamed(t, manifest, "source_map").Path)
				if err != nil || !strings.Contains(string(copied), row.has) || strings.Contains(string(copied), row.gone) {
					t.Fatalf("not the canonical copy: %v\n%s", err, copied)
				}
				// Already normalized: the copy built again is the same bytes.
				again := h.mustRun(Request{PipelineID: "test.build.pipeline", Sources: fromAUB,
					Inputs: map[string]string{"source_map": h.sourceMap("again.map", string(copied))}})
				second, err := os.ReadFile(inputNamed(t, again, "source_map").Path)
				if err != nil || string(second) != string(copied) {
					t.Fatalf("the canonical copy did not stay as it was: %v\n%s", err, second)
				}
			}

			// The user's own file on their own disk is staged as it is.
			before := jobsStarted(t, h)
			request.Sources = nil
			local := h.mustRun(request)
			staged, err := os.ReadFile(inputNamed(t, local, "source_map").Path)
			if err != nil || string(staged) != row.text || jobsStarted(t, h)-before != 3 {
				t.Fatalf("a local map was not staged as it is: %v, %d jobs", err, jobsStarted(t, h)-before)
			}
			if original, _ := os.ReadFile(source); string(original) != row.text {
				t.Fatal("the source map was written")
			}
		})
	}
}
