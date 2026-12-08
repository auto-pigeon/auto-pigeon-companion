package main

// `NEW_1027` (auto-pigeon-editor #34): `map-facts` counts a map's point
// entities with the reader the compile boundary uses, and writes nothing.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
