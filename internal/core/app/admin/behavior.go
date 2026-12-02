package admin

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Behavior signals (T-15; ADR-0012, ADR-0048): the review queue of
// behavior_flags. A flag is counts only: the queue shows the target (a
// tayfa's name and state, or a user's display name), the signals and the
// highest counts. An open tayfa flag keeps the tayfa's events out of Keşfet
// until it is decided (discover_event_visible). The decision's audit entry names the tayfa or the user.

// Platform audit actions of the behavior signals.
const (
	ActionSignalCleared  = "moderation.signal_cleared"
	ActionSignalActioned = "moderation.signal_actioned"
)

// Targets of a behavior flag.
const (
	SignalTargetTayfa = "tayfa"
	SignalTargetUser  = "user"
)

// BehaviorFlag is an open behavior flag.
type BehaviorFlag struct {
	ID         id.ID
	TargetType string // SignalTargetTayfa or SignalTargetUser
	TargetID   id.ID
	Signals    []string
	// The highest counts seen; zero when the signal is not among Signals.
	// DMLimitDays: days chat saw the daily request limit reached.
	Reporters, Joins, NewAccountJoins, Departures, AdminBlockers, DMLimitDays int
	CreatedAt, UpdatedAt                                                      time.Time

	// Tayfa flags.
	TayfaName      string
	ActiveMembers  int
	TayfaDeleted   bool
	TayfaSuspended bool
	// User flags: the display name; empty when unknown or deleted.
	UserName string
}

// ListBehaviorFlags lists the open behavior flags, oldest first, at most
// 200.
func (s *Service) ListBehaviorFlags(ctx context.Context, c auth.AdminClaims) ([]BehaviorFlag, error) {
	if _, err := s.caller(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.q.AdminListBehaviorFlags(ctx)
	if err != nil {
		return nil, fmt.Errorf("davranış kuyruğu: %w", err)
	}
	out := make([]BehaviorFlag, len(rows))
	for i, r := range rows {
		out[i] = BehaviorFlag{
			ID: idOf(r.ID), TargetType: r.TargetType, TargetID: idOf(r.TargetID), Signals: r.Signals,
			Reporters: count(r.Reporters), Joins: count(r.Joins), NewAccountJoins: count(r.NewAccountJoins),
			Departures: count(r.Departures), AdminBlockers: count(r.AdminBlockers), DMLimitDays: count(r.DmLimitDays),
			CreatedAt: timeOf(r.CreatedAt), UpdatedAt: timeOf(r.UpdatedAt),
			TayfaName: r.TayfaName.String, ActiveMembers: int(r.ActiveMembers),
			TayfaDeleted: r.TayfaDeletedAt.Valid, TayfaSuspended: r.TayfaSuspendedAt.Valid,
			UserName: r.UserName.String,
		}
	}
	return out, nil
}

// DecideBehaviorFlag closes an open behavior flag as FlagCleared or
// FlagActioned. What happened before the decision is not counted again for
// the target.
func (s *Service) DecideBehaviorFlag(ctx context.Context, c auth.AdminClaims, flag id.ID, decision, reason string) error {
	action := ""
	switch decision {
	case FlagCleared:
		action = ActionSignalCleared
	case FlagActioned:
		action = ActionSignalActioned
	default:
		return problem("decision", "karar seçilmeli")
	}
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		f, err := q.AdminLockBehaviorFlag(ctx, flag.PG())
		if err != nil {
			return notFound(err, problem("flag_id", "açık işaret yok"))
		}
		if f.Status != "open" {
			return problem("flag_id", "açık işaret yok")
		}
		n, err := q.AdminDecideBehaviorFlag(ctx, store.AdminDecideBehaviorFlagParams{
			ID: flag.PG(), Status: decision, Now: ts(s.cfg.Now().UTC().Truncate(time.Microsecond)),
		})
		if err != nil {
			return fmt.Errorf("işaret kararı: %w", err)
		}
		if n != 1 {
			return problem("flag_id", "açık işaret yok")
		}
		target := idOf(f.TargetID)
		if f.TargetType == SignalTargetTayfa {
			return audit(ctx, q, cl, target, action, "tayfa", target, reason, nil)
		}
		return audit(ctx, q, cl, id.ID{}, action, "user", target, reason, nil)
	})
}

func count(v pgtype.Int4) int { return int(v.Int32) }
