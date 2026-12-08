package build

import "context"

// PointEntitiesFunc says how many point entities the map at path holds:
// entities other than worldspawn with no brush or patch. An error is "cannot
// say". converter.PointEntities is the one production implementation.
type PointEntitiesFunc func(ctx context.Context, path string) (int, error)
