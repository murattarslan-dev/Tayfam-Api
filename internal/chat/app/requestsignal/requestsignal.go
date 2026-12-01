// Package requestsignal counts the days each user reached the daily direct
// message request limit and tells core about the users over the threshold:
// the behavior signal "mass message requests to strangers" (T-15; ADR-0012
// "Kötüye kullanım tespiti", ADR-0048; project document 06-moderasyon §3:
// reaching the daily request limit 3 times in 7 days).
//
// A request is a conversation opened as a request (core answered "request":
// not friends and no shared event history; package dm). Declined requests
// count too. chat does not keep which limit core gave (5 for a new member
// of the shared tayfa, 20 otherwise), so a day counts when the user opened
// at least DailyRequests requests that day (Europe/Istanbul); the default is
// the lower limit. Only the sender's ID and the count are read and sent; no
// message, recipient or conversation leaves chat. The count goes to core as
// chat.requests_counted through the outbox (package corerelay); core keeps
// the flag and decides nothing is counted twice after the panel's
// decision. Nothing is logged but the number of users.
//
// The pass runs at start and then every Interval (a day by default); chat
// runs one replica (ADR-0005). A restart may send the same count again,
// which core applies without harm.
package requestsignal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/corerelay"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Defaults: the project document's starting values.
const (
	DefaultWindow        = 7 * 24 * time.Hour
	DefaultDailyRequests = 5
	DefaultLimitDays     = 3
	DefaultInterval      = 24 * time.Hour
)

// maxUsers bounds the users reported in one pass.
const maxUsers = 1000

// Config wires a Service.
type Config struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Window is how far back requests are counted
	// (BEHAVIOR_SIGNAL_DM_WINDOW).
	Window time.Duration
	// DailyRequests is the requests in a day that count as reaching the
	// limit (BEHAVIOR_SIGNAL_DM_DAILY_REQUESTS).
	DailyRequests int
	// LimitDays is the number of such days that flags a user
	// (BEHAVIOR_SIGNAL_DM_LIMIT_DAYS).
	LimitDays int
	// Interval between passes; zero means DefaultInterval.
	Interval time.Duration
}

// Service runs the pass.
type Service struct {
	cfg Config
}

// New returns a Service. A window outside 1–30 days, a daily count below 2
// or a number of days outside 1 and the window's days is refused, so the
// service does not start with it.
func New(cfg Config) (*Service, error) {
	if cfg.Pool == nil || cfg.Log == nil {
		return nil, errors.New("requestsignal: eksik yapılandırma")
	}
	if cfg.Window < 24*time.Hour || cfg.Window > 30*24*time.Hour {
		return nil, errors.New("BEHAVIOR_SIGNAL_DM_WINDOW: 1 gün ile 30 gün arasında olmalı")
	}
	if cfg.DailyRequests < 2 || cfg.DailyRequests > 1000 {
		return nil, errors.New("BEHAVIOR_SIGNAL_DM_DAILY_REQUESTS: 2 ile 1000 arasında olmalı")
	}
	if cfg.LimitDays < 1 || cfg.LimitDays > int(cfg.Window/(24*time.Hour))+1 {
		return nil, errors.New("BEHAVIOR_SIGNAL_DM_LIMIT_DAYS: 1 ile pencerenin gün sayısı arasında olmalı")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	return &Service{cfg: cfg}, nil
}

// Run runs Count at start and then every Interval until ctx is done.
func (s *Service) Run(ctx context.Context) error {
	t := time.NewTicker(s.cfg.Interval)
	defer t.Stop()
	for {
		if n, err := s.Count(ctx); err != nil && ctx.Err() == nil {
			s.cfg.Log.WarnContext(ctx, "mesaj isteği sinyali sayılamadı", slog.String("hata", err.Error()))
		} else if n > 0 {
			s.cfg.Log.InfoContext(ctx, "mesaj isteği sinyali", slog.Int("kişi", n))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Count writes chat.requests_counted for every user who reached the daily
// limit on at least LimitDays days within the window ending now, in one
// transaction, and returns how many users.
func (s *Service) Count(ctx context.Context) (int, error) {
	since := s.cfg.Now().UTC().Truncate(time.Microsecond).Add(-s.cfg.Window)
	n := 0
	err := pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		rows, err := store.New(tx).CountRequestLimitDays(ctx, store.CountRequestLimitDaysParams{
			Since: pgtype.Timestamptz{Time: since, Valid: true}, DailyRequests: int32(s.cfg.DailyRequests), // #nosec G115 -- validated
			MinDays: int32(s.cfg.LimitDays), N: maxUsers, // #nosec G115 -- validated
		})
		if err != nil {
			return fmt.Errorf("istek sayımı: %w", err)
		}
		for _, r := range rows {
			if err := corerelay.RequestsCounted(ctx, tx, id.ID(r.UserID.Bytes), int(r.LimitDays), since); err != nil {
				return err
			}
		}
		n = len(rows)
		return nil
	})
	return n, err
}
