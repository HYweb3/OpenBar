package market

import (
	"context"
	"time"
)

// Option is a normalized option observation. Strike, Underlying (the
// expiry-specific reference price) and Index (the spot index, or zero if
// unavailable) are in the same quote currency. OI is in underlying units,
// including any contract multiplier; IV is a fraction (0.5 for 50%).
// Expiry is the settlement time in UTC.
type Option struct {
	Strike     float64
	Expiry     time.Time
	Call       bool
	OI, IV     float64
	Underlying float64
	Index      float64
}

// OptionsProvider retrieves normalized options on one underlying, across
// strikes and expiries. The symbol is the provider's underlying identifier.
type OptionsProvider interface {
	Options(ctx context.Context, underlying string) ([]Option, error)
}
