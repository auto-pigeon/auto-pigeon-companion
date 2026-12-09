package main

// `NEW_1027` (auto-pigeon-editor #34): `map-facts` counts a map's point
// entities with the reader the compile boundary uses, and writes nothing.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMapFactsCountsPointEntities(t *testing.T) {
	face := "( -64 -64 -16 ) ( -64 -63 -16 ) ( -64 -64 -15 ) {fence 0 0 0 1 1\n"
	box := "{\n" + face + face + face + face + face + face + "}\n"
	world := "{\n\"classname\" \"worldspawn\"\n" + box + "}\n"
	wall := "{\n\"classname\" \"func_wall\"\n" + box + "}\n"
	start := "{\n\"classname\" \"info_player_start\"\n\"origin\" \"0 0 32\"\n}\n"
	for name, c := range map[string]struct {
		text string
		want int
	}{
		"worldspawn alone":                     {world, 0},
		"a brush entity":                       {world + wall, 0},
		"a worldspawn with no brush":           {"{\n\"classname\" \"worldspawn\"\n}\n", 0},
		"a player start":                       {world + wall + start, 1},
		"two, one with a BOM":                  {"\xEF\xBB\xBF" + world + start + start, 2},
		"an entity with no keys but an origin": {world + "{\n\"origin\" \"1 2 3\"\n}\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "room.map")
			if err := os.WriteFile(input, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr := invoke(t, context.Background(), "map-facts", "--input", input, "--json")
			var result struct {
				PointEntities *int `json:"point_entities"`
			}
			if code != exitOK || json.Unmarshal([]byte(stdout), &result) != nil || result.PointEntities == nil ||
				*result.PointEntities != c.want {
				t.Fatalf("exit %d, %s%s, want %d", code, stdout, stderr, c.want)
			}
			entries, err := os.ReadDir(dir)
			after, readErr := os.ReadFile(input)
			if err != nil || readErr != nil || len(entries) != 1 || string(after) != c.text {
				t.Fatalf("map-facts wrote something: %v %v %d", err, readErr, len(entries))
			}
		})
	}

	// A map it cannot read is no count at all.
	broken := filepath.Join(t.TempDir(), "broken.map")
	if err := os.WriteFile(broken, []byte(world+"{\n\"classname\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := invoke(t, context.Background(), "map-facts", "--input", broken, "--json")
	if code != exitFailed || stdout != "" {
		t.Fatalf("exit %d with %q for a map that does not read", code, stdout)
	}
}

// `NEW_1070` (auto-pigeon-editor #34): the guard refuses on a count of none, so
// the one way it can hurt a user is to count none in a map that holds a point
// entity. These are the shapes `qbsp` compiles that the first table did not
// spell: a Quake II face with its contents, flags and value, Valve 220 texture
// axes, Windows line ends, `//` comments, and an entity made of a patch only.
// Each is asked with and without a start, and the count is the answer a
// compiler would need, or no count at all — which is a map compiled as before.
func TestMapFactsDoesNotCountNoneInAMapQbspCompiles(t *testing.T) {
	plane := func(face string) string {
		return "( -64 -64 -16 ) ( -64 -63 -16 ) ( -64 -64 -15 ) " + face + "\n"
	}
	brush := func(face string) string {
		return "{\n" + plane(face) + plane(face) + plane(face) + plane(face) + plane(face) + plane(face) + "}\n"
	}
	world := func(face string) string { return "{\n\"classname\" \"worldspawn\"\n" + brush(face) + "}\n" }
	start := "{\n\"classname\" \"info_player_start\"\n\"origin\" \"0 0 32\"\n}\n"
	patch := "{\n\"classname\" \"func_wall\"\n{\npatchDef2\n{\nfence\n( 3 3 0 0 0 )\n(\n" +
		"( ( 0 0 0 0 0 ) ( 0 32 0 0 1 ) ( 0 64 0 0 2 ) )\n" +
		"( ( 32 0 0 1 0 ) ( 32 32 0 1 1 ) ( 32 64 0 1 2 ) )\n" +
		"( ( 64 0 0 2 0 ) ( 64 32 0 2 1 ) ( 64 64 0 2 2 ) )\n)\n}\n}\n}\n"
	faces := map[string]string{
		"quake 1":                           "fence 0 0 0 1 1",
		"quake 2 with contents flags value": "e1u1/wall 0 0 0 0.5 0.5 0 0 0",
		"valve 220":                         "fence [ 1 0 0 0 ] [ 0 -1 0 0 ] 0 1 1",
		"valve 220 quake 2":                 "e1u1/wall [ 1 0 0 0 ] [ 0 -1 0 0 ] 0 1 1 4 0 0",
	}
	crlf := func(text string) string { return strings.ReplaceAll(text, "\n", "\r\n") }
	for format, face := range faces {
		for name, c := range map[string]struct {
			text string
			want int
		}{
			"no start":                 {world(face), 0},
			"a start":                  {world(face) + start, 1},
			"a start, windows ends":    {crlf(world(face) + start), 1},
			"a start after a comment":  {"// map made by hand\n" + world(face) + "// the player\n" + start, 1},
			"a patch is not a point":   {world(face) + patch, 0},
			"a patch and a start":      {world(face) + patch + start, 1},
			"no start, windows ends":   {crlf(world(face)), 0},
			"a start, a trailing note": {world(face) + start + "// end\n", 1},
		} {
			t.Run(format+"/"+name, func(t *testing.T) {
				input := filepath.Join(t.TempDir(), "room.map")
				if err := os.WriteFile(input, []byte(c.text), 0o600); err != nil {
					t.Fatal(err)
				}
				code, stdout, stderr := invoke(t, context.Background(), "map-facts", "--input", input, "--json")
				if code != exitOK {
					// No count is not a refusal: the map is compiled as it was before the guard,
					// which is what an unsupported shape must do. Only a start that was read and
					// not counted would be a defect, and that needs a count.
					if stdout != "" {
						t.Fatalf("exit %d but a count was printed: %q", code, stdout)
					}
					t.Logf("%s/%s: no count (exit %d: %s), so the map is left to the compiler", format, name, code, strings.TrimSpace(stderr))
					return
				}
				var result struct {
					PointEntities *int `json:"point_entities"`
				}
				if json.Unmarshal([]byte(stdout), &result) != nil || result.PointEntities == nil {
					t.Fatalf("exit 0 with %q", stdout)
				}
				if *result.PointEntities != c.want {
					t.Fatalf("counted %d point entities, want %d: a map with a start must never count none", *result.PointEntities, c.want)
				}
			})
		}
	}
}
