// internal/provider/provider.go
package provider

import (
	"context"

	"cortex/api/internal/types"
)

// Provider collects one card's payload.
type Provider interface {
	ID() types.CardId
	Collect(ctx context.Context) (any, error)
}

type funcProvider struct {
	id types.CardId
	fn func(context.Context) (any, error)
}

func (p funcProvider) ID() types.CardId                       { return p.id }
func (p funcProvider) Collect(c context.Context) (any, error) { return p.fn(c) }
