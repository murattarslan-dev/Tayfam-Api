package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/signals"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
)

// JobBehaviorSignals counts the behavior signals and flags the tayfas over
// a threshold for the panel (T-15; ADR-0012, ADR-0048; package signals).
const JobBehaviorSignals = "behavior-signals"

// DefaultBehaviorSignalsInterval: daily, with a one-day window by default.
const DefaultBehaviorSignalsInterval = 24 * time.Hour

// DetectBehaviorSignals counts the tayfa signals of the configured window in
// one transaction, then deletes the flags closed a year ago, and returns
// how many flags it wrote and deleted. Running it again in the same window
// changes no flag but its update time. Nothing is logged but the count.
func (s *Service) DetectBehaviorSignals(ctx context.Context) (int, error) {
	now := s.now()
	n, err := s.batch(ctx, JobBehaviorSignals, func(q *store.Queries) (int, error) {
		flagged, err := signals.Detect(ctx, q, s.cfg.Signals, now)
		if err != nil {
			return 0, err
		}
		expired, err := signals.Expire(ctx, q, now)
		return flagged + expired, err
	})
	if errors.Is(err, errLocked) {
		return 0, nil
	}
	return n, err
}
