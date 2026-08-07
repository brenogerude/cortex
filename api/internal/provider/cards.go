// internal/provider/cards.go
package provider

import (
	"context"

	"cortex/api/internal/types"
)

// Cards returns one Provider per dashboard card. Every collector is real and
// read-only against the host it runs on (sysfs, /proc, /etc/fstab, smartctl,
// btrfs). On a host without these tools (a Mac dev box) the commands fail and each card degrades to
// an empty payload with LastErr set, never to fabricated numbers.
func Cards() []Provider {
	return []Provider{
		funcProvider{types.CardDrives, collectDrives},
		funcProvider{types.CardFilesystems, collectFilesystems},
		funcProvider{types.CardScrub, collectScrub},
		funcProvider{types.CardSnapshots, collectSnapshots},
		funcProvider{types.CardMounts, collectMounts},
	}
}

// CardIDs lists every card a Cards() provider set publishes, for callers that
// need the set without running collectors (tests).
var CardIDs = []types.CardId{
	types.CardDrives, types.CardFilesystems, types.CardScrub, types.CardSnapshots, types.CardMounts,
}

// collectorCtx guards against a nil context from callers that do not carry one.
func collectorCtx(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
