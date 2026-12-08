package converter

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/failure"
)

// PointEntities asks the converter how many point entities the map at path
// holds (`map-facts`, protocol 1.2; cmd/mapio facts.go). It only reads. An
// error is no verdict — this converter cannot say — which is not the same as
// none.
func PointEntities(ctx context.Context, runner Runner, path string) (int, error) {
	if runner == nil {
		return 0, failure.As(failure.ConverterUnavailable, ErrNoConverter)
	}
	stdout, err := runner.Run(ctx, "map-facts", "--input", path, "--json")
	if err != nil {
		return 0, err
	}
	var result struct {
		PointEntities *int `json:"point_entities"`
	}
	if err := json.Unmarshal(stdout, &result); err != nil || result.PointEntities == nil || *result.PointEntities < 0 {
		return 0, fmt.Errorf("%w: map-facts did not say how many point entities the map holds", ErrOutputNotJSON)
	}
	return *result.PointEntities, nil
}
