package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/auto-pigeon/auto-pigeon-libraries/go/mapio/quake3map"
)

// map-facts reads a map and says what the Companion asks before it starts a
// compiler (`NEW_1027`, auto-pigeon-editor #34): how many point entities it
// holds. `qbsp` floods the map from its point entities to tell the inside from
// the outside, so the Companion builds no Quake 1 or 2 map that has none
// (internal/build pointentity.go).
//
//	auto-pigeon-mapio map-facts --input <file.map> [--json]
//
// A point entity is any entity after worldspawn that holds no brush and no
// patch. It reads with `go/mapio/quake3map`, the reader `canonical-map` uses,
// and writes nothing. A map that reader cannot read whole gets no count: the
// Companion then leaves the compiler to say what is wrong with it, as before.
func runMapFacts(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("map-facts", flag.ContinueOnError)
	flags.SetOutput(stderr)
	input := flags.String("input", "", "the map to read")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	if flags.Parse(args) != nil || *input == "" || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: "+Program+" map-facts --input <file.map> [--json]")
		return exitUsage
	}
	text, code := readMapInput(stderr, *input)
	if text == nil {
		return code
	}
	text = bytes.TrimPrefix(text, []byte("\xEF\xBB\xBF"))
	parsed, err := quake3map.Parse(context.Background(), string(text))
	if err != nil {
		return terminal(stderr, "map_unreadable", "the map was not read", "it does not read as a map")
	}
	if len(parsed.Errors) > 0 {
		first := parsed.Errors[0]
		return terminal(stderr, "map_unreadable", "the map was not read",
			fmt.Sprintf("it does not read as a map (%s at line %d)", first.Code, first.Line))
	}
	result := mapFacts{Input: *input, PointEntities: pointEntities(parsed.Entities)}
	if *asJSON {
		if err := json.NewEncoder(stdout).Encode(result); err != nil {
			return terminal(stderr, "io_error", "the result could not be written", err.Error())
		}
		return exitOK
	}
	fmt.Fprintf(stdout, "point entities: %d\n", result.PointEntities)
	return exitOK
}

// mapFacts is what `map-facts --json` prints.
type mapFacts struct {
	Input         string `json:"input"`
	PointEntities int    `json:"point_entities"`
}

// pointEntities counts the entities after the first (worldspawn) that hold keys
// only. In doubt — no classname, an unusual one — an entity counts, because a
// count of none stops a build.
func pointEntities(entities []*quake3map.Entity) int {
	count := 0
	for index, entity := range entities {
		geometry, world := false, index == 0
		for _, item := range entity.Content {
			switch item := item.(type) {
			case quake3map.Property:
				world = world || (item.Key == "classname" && item.Value == "worldspawn")
			default:
				geometry = true
			}
		}
		if !geometry && !world {
			count++
		}
	}
	return count
}
