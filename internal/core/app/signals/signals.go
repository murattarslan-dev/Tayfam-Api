// Package signals computes the behavior signals (T-15; ADR-0012 "Kötüye
// kullanım tespiti", ADR-0048; project document 06-moderasyon §3) and keeps
// their review flags (behavior_flags). A signal is a count that crossed its
// threshold within its window; no content, text or list of people is read,
// kept or logged:
//
//	reports      many reports: distinct people who reported a tayfa (it or
//	             its content) or a user (them or what they wrote) within
//	             ReportsWindow, at least Reporters (tayfa and user flags)
//	growth       fast growth with new accounts: a tayfa of at least
//	             MinMembers active members with at least GrowthMinJoins
//	             joins within GrowthWindow, where more than
//	             NewAccountPercent of those who joined within GrowthWindow
//	             have accounts younger than NewAccountAge
//	departures   mass leaving or blocking an admin: a tayfa of at least
//	             MinMembers (active members plus those who left) where more
//	             than DeparturePercent left within DeparturesWindow, or at
//	             least AdminBlockers members blocked the same active admin
//	dm_requests  mass message requests to strangers: chat counts the days a
//	             user reached the daily request limit and sends the count
//	             (a user flag; package requestsignal in chat)
//
// A target has at most one open flag; a new signal joins it and the counts
// keep the highest value seen. Anything that happened before the target's
// last decision is not counted again, so "nothing wrong" on the panel starts
// the count over. An open tayfa flag keeps the tayfa's events out of Keşfet
// (discover_event_visible, like the term check; the platform owner's
// decision of 2026-12-01); a user flag hides nothing. Nothing is blocked.
package signals

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Signals (behavior_flags.signals).
const (
	Reports    = "reports"
	Growth     = "growth"
	Departures = "departures"
	DMRequests = "dm_requests"
)

// Default thresholds: the starting values of the project document
// (06-moderasyon §3), tuned during the pilot by the false positive rate.
const (
	DefaultReportsWindow     = 24 * time.Hour
	DefaultReporters         = 3
	DefaultMinMembers        = 10
	DefaultGrowthWindow      = 7 * 24 * time.Hour
	DefaultGrowthMinJoins    = 5
	DefaultNewAccountPercent = 60
	DefaultNewAccountAge     = 7 * 24 * time.Hour
	DefaultDeparturesWindow  = 7 * 24 * time.Hour
	DefaultDeparturePercent  = 30
	DefaultAdminBlockers     = 3
)

// Thresholds are the configured limits (BEHAVIOR_SIGNAL_* environment
// variables, cmd/core). Percentages are "more than".
type Thresholds struct {
	ReportsWindow     time.Duration
	Reporters         int
	MinMembers        int
	GrowthWindow      time.Duration
	GrowthMinJoins    int
	NewAccountPercent int
	NewAccountAge     time.Duration
	DeparturesWindow  time.Duration
	DeparturePercent  int
	AdminBlockers     int
}

// Defaults returns the default thresholds.
func Defaults() Thresholds {
	return Thresholds{
		ReportsWindow: DefaultReportsWindow, Reporters: DefaultReporters, MinMembers: DefaultMinMembers,
		GrowthWindow: DefaultGrowthWindow, GrowthMinJoins: DefaultGrowthMinJoins, NewAccountPercent: DefaultNewAccountPercent, NewAccountAge: DefaultNewAccountAge,
		DeparturesWindow: DefaultDeparturesWindow, DeparturePercent: DefaultDeparturePercent, AdminBlockers: DefaultAdminBlockers,
	}
}

// Validate refuses a threshold that would flag everything or nothing.
func (t Thresholds) Validate() error {
	var errs []error
	window := func(name string, d time.Duration) {
		if d < time.Hour || d > 30*24*time.Hour {
			errs = append(errs, fmt.Errorf("%s: 1 saat ile 30 gün arasında olmalı", name))
		}
	}
	between := func(name string, v, lo, hi int) {
		if v < lo || v > hi {
			errs = append(errs, fmt.Errorf("%s: %d ile %d arasında olmalı", name, lo, hi))
		}
	}
	window("BEHAVIOR_SIGNAL_REPORTS_WINDOW", t.ReportsWindow)
	window("BEHAVIOR_SIGNAL_GROWTH_WINDOW", t.GrowthWindow)
	window("BEHAVIOR_SIGNAL_DEPARTURES_WINDOW", t.DeparturesWindow)
	window("BEHAVIOR_SIGNAL_NEW_ACCOUNT_AGE", t.NewAccountAge)
	between("BEHAVIOR_SIGNAL_REPORTERS", t.Reporters, 2, 10000)
	between("BEHAVIOR_SIGNAL_MIN_MEMBERS", t.MinMembers, 2, 100000)
	between("BEHAVIOR_SIGNAL_GROWTH_MIN_JOINS", t.GrowthMinJoins, 1, 100000)
	between("BEHAVIOR_SIGNAL_NEW_ACCOUNT_PERCENT", t.NewAccountPercent, 0, 99)
	between("BEHAVIOR_SIGNAL_DEPARTURE_PERCENT", t.DeparturePercent, 0, 99)
	between("BEHAVIOR_SIGNAL_ADMIN_BLOCKERS", t.AdminBlockers, 2, 100000)
	return errors.Join(errs...)
}

// FlagRetention: a closed flag is deleted this long after its decision.
const FlagRetention = 365 * 24 * time.Hour

// batch bounds the tayfas one signal flags in one run; the rest come on the
// next run.
const batch = 500

// AccountFloor is the smallest UUIDv7 of t's millisecond: every account
// made at t or later has an ID at or above it (identity makes user IDs as
// UUIDv7 at sign-up).
func AccountFloor(t time.Time) id.ID {
	var u id.ID
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(t.UnixMilli())) // #nosec G115 -- times after 1970
	copy(u[0:6], b[2:8])
	u[6] = 0x70
	u[8] = 0x80
	return u
}

// Detect counts the signals of the windows ending at now and opens or
// updates the flags of the tayfas and users over a threshold. It returns
// how many flags it wrote (a target with two signals counts twice).
func Detect(ctx context.Context, q *store.Queries, th Thresholds, now time.Time) (int, error) {
	n := 0
	reportsSince := ts(now.Add(-th.ReportsWindow))
	reports, err := q.SignalReports(ctx, store.SignalReportsParams{Since: reportsSince, MinReporters: int32(th.Reporters), N: batch}) // #nosec G115 -- validated
	if err != nil {
		return n, fmt.Errorf("şikâyet sinyali: %w", err)
	}
	for _, r := range reports {
		if err := upsertTayfa(ctx, q, r.TayfaID, Reports, now, func(p *store.UpsertTayfaBehaviorFlagParams) {
			p.Reporters = int4(r.Reporters)
		}); err != nil {
			return n, err
		}
		n++
	}
	users, err := q.SignalUserReports(ctx, store.SignalUserReportsParams{Since: reportsSince, MinReporters: int32(th.Reporters), N: batch}) // #nosec G115 -- validated
	if err != nil {
		return n, fmt.Errorf("kişi şikâyet sinyali: %w", err)
	}
	for _, r := range users {
		if _, err := q.UpsertUserBehaviorFlag(ctx, store.UpsertUserBehaviorFlagParams{
			ID: id.New().PG(), UserID: r.UserID, Signals: []string{Reports}, Reporters: int4(r.Reporters), Now: ts(now),
		}); err != nil {
			return n, fmt.Errorf("davranış işareti: %w", err)
		}
		n++
	}
	growth, err := q.SignalGrowth(ctx, store.SignalGrowthParams{
		NewAccountFloor: AccountFloor(now.Add(-th.NewAccountAge)).PG(), Since: ts(now.Add(-th.GrowthWindow)),
		MinJoins: int32(th.GrowthMinJoins), MinMembers: int32(th.MinMembers), // #nosec G115 -- validated
		MinNewPercent: int32(th.NewAccountPercent), N: batch, // #nosec G115 -- validated
	})
	if err != nil {
		return n, fmt.Errorf("büyüme sinyali: %w", err)
	}
	for _, r := range growth {
		if err := upsertTayfa(ctx, q, r.TayfaID, Growth, now, func(p *store.UpsertTayfaBehaviorFlagParams) {
			p.Joins, p.NewAccountJoins = int4(r.Joins), int4(r.NewAccountJoins)
		}); err != nil {
			return n, err
		}
		n++
	}
	departures, err := q.SignalDepartures(ctx, store.SignalDeparturesParams{
		Since: ts(now.Add(-th.DeparturesWindow)), MinMembers: int32(th.MinMembers), // #nosec G115 -- validated
		MinDeparturePercent: int32(th.DeparturePercent), MinAdminBlockers: int32(th.AdminBlockers), N: batch, // #nosec G115 -- validated
	})
	if err != nil {
		return n, fmt.Errorf("ayrılma sinyali: %w", err)
	}
	for _, r := range departures {
		if err := upsertTayfa(ctx, q, r.TayfaID, Departures, now, func(p *store.UpsertTayfaBehaviorFlagParams) {
			p.Departures, p.AdminBlockers = int4(r.Departures), int4(r.AdminBlockers)
		}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func upsertTayfa(ctx context.Context, q *store.Queries, tayfa pgtype.UUID, signal string, now time.Time, set func(*store.UpsertTayfaBehaviorFlagParams)) error {
	p := store.UpsertTayfaBehaviorFlagParams{ID: id.New().PG(), TayfaID: tayfa, Signals: []string{signal}, Now: ts(now)}
	set(&p)
	if err := q.UpsertTayfaBehaviorFlag(ctx, p); err != nil {
		return fmt.Errorf("davranış işareti: %w", err)
	}
	return nil
}

// Requests is chat's count of the days within the window starting at
// WindowStart on which a user reached the daily request limit.
type Requests struct {
	User        id.ID
	LimitDays   int
	WindowStart time.Time
}

// ApplyRequests opens or updates the user's flag. It does nothing when the
// user's flag was decided after the window started or the account was
// deleted. Applying the same count again changes nothing but the update
// time, so the relay may deliver it more than once.
func ApplyRequests(ctx context.Context, q *store.Queries, r Requests, now time.Time) error {
	if r.User == (id.ID{}) || r.LimitDays < 1 || r.LimitDays > 366 || r.WindowStart.IsZero() {
		return errors.New("signals: geçersiz istek sayımı")
	}
	if _, err := q.UpsertUserBehaviorFlag(ctx, store.UpsertUserBehaviorFlagParams{
		ID: id.New().PG(), UserID: r.User.PG(), Signals: []string{DMRequests},
		DmLimitDays: int4(int32(r.LimitDays)), Now: ts(now), CountedSince: ts(r.WindowStart), // #nosec G115 -- bounded
	}); err != nil {
		return fmt.Errorf("istek işareti: %w", err)
	}
	return nil
}

// Expire deletes the flags closed FlagRetention ago and returns how many.
func Expire(ctx context.Context, q *store.Queries, now time.Time) (int, error) {
	n, err := q.DeleteOldBehaviorFlags(ctx, ts(now.Add(-FlagRetention)))
	if err != nil {
		return 0, fmt.Errorf("davranış işareti saklama: %w", err)
	}
	return int(n), nil //nolint:gosec // row count
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t.UTC(), Valid: true} }

func int4(v int32) pgtype.Int4 { return pgtype.Int4{Int32: v, Valid: true} }
