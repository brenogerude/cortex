// pkg/shared/base/power.go - the core's power switch, as the HTTP layer and
// the cluster take it.
package base

import (
	"context"

	"cortex/api/internal/httpapi"
	"cortex/api/internal/power"
)

// powerOf adapts sw to httpapi.Power.
func powerOf(sw *power.Switch) httpapi.Power {
	return func(ctx context.Context, action string) (func(), error) {
		a, err := power.Parse(action)
		if err != nil {
			return nil, err
		}
		return sw.Prepare(ctx, a)
	}
}
