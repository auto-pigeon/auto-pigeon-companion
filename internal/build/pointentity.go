package build

import (
	"context"
	"errors"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
)

// A Quake 1 or Quake II map with no point entity is not compiled (`NEW_1027`,
// auto-pigeon-editor #34).
//
// `qbsp` floods a map from its point entities to tell the inside from the
// outside. With none it fills nothing and writes a BSP that is not sealed into
// anything; EricW 0.18.1 crashed on four floating brushes and no point entity
// (`NEW_267`). So the build says what to add and starts no compiler. The check
// is on the staged file, local or from Auto-Pigeon, and is made by the bundled
// converter, which has the map reader; the Companion has none.
//
// Only a count of none refuses. A map the reader cannot count, or a Companion
// with no converter, compiles as it did before. Quake III is not asked:
// Q3Map2 is another compiler and nothing was measured on it. A point entity at
// `0 0 0` counts here, although `qbsp` does not flood from it, because that map
// does hold one; the remedy says to keep it away from the origin.

// PointEntitiesFunc says how many point entities the map at path holds:
// entities other than worldspawn with no brush or patch. An error is "cannot
// say". converter.PointEntities is the one production implementation.
type PointEntitiesFunc func(ctx context.Context, path string) (int, error)

// errNoPointEntity is the refusal, with what to do about it.
var errNoPointEntity = errors.New("this map has no point entity, so qbsp has nothing to tell the inside of " +
	"the map from the outside: nothing was compiled. Add an info_player_start inside the map, away from the " +
	"world origin (0 0 0), close any holes, save the map, and build again")

// readByQbsp reports a pipeline input that is a map ericw `qbsp` compiles.
func readByQbsp(role string) bool { return role == "q1.map.source" || role == "q2.map.source" }

// checkPointEntity refuses a staged `qbsp` map that has no point entity.
func (r *Runner) checkPointEntity(ctx context.Context, role, staged string) error {
	if r.options.PointEntities == nil || !readByQbsp(role) {
		return nil
	}
	count, err := r.options.PointEntities(ctx, staged)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		// Not the error's own text: it is a converter's report about the
		// user's map, and the compiler is about to say what is wrong with it.
		r.options.Logf("build: the map was not checked for a point entity, and is compiled as it is")
	case count == 0:
		return failure.As(failure.MapNoPointEntity, errNoPointEntity)
	}
	return nil
}
