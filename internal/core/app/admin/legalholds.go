package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/legalhold"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Legal hold on the panel (issue #378; ADR-0012 "Delil dondurma",
// ADR-0049; project doc 06-moderasyon §5). Only the platform owner holds
// evidence and records reports to authorities. The platform audit entry
// names the hold's report (otherwise its tayfa: identity's audit log knows
// neither holds nor content); the written reason is there and nowhere
// else. The outbox event also carries the hold's ID and, for a notice, its
// kind, authority and date, but identity keeps only the action, the target
// and the reason: the notice's details (with its reference, an application
// or file number) are kept on the notice in core and shown on the panel.

// Platform audit actions of legal holds.
const (
	ActionHoldPlace   = "legal_hold.place"
	ActionHoldExtend  = "legal_hold.extend"
	ActionHoldRelease = "legal_hold.release"
	// ActionHoldNotice is the project doc's authority_report record.
	ActionHoldNotice = "legal_hold.authority_report"
)

// noticeReferenceMax bounds a notice's reference (the same CHECK is in the
// database).
const noticeReferenceMax = 100

// noticeLookback bounds how far back a notice's date may be.
const noticeLookback = 10 * 365 * 24 * time.Hour

// dateLayout is a notice's date.
const dateLayout = "2006-01-02"

// LegalHold is a hold with its notices.
type LegalHold struct {
	ID          id.ID
	TargetType  string
	Target      id.ID
	Tayfa       id.ID // zero: none
	TayfaName   string
	Report      id.ID // zero: none
	Category    string
	Source      string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	EndedAt     time.Time // zero while active
	ReleaseKind string    // empty while active
	Notices     []LegalHoldNotice
}

// LegalHoldNotice is a record of a report to an authority, a request from
// one or a delivery to one.
type LegalHoldNotice struct {
	ID         id.ID
	Kind       string
	Authority  string
	OccurredOn string // YYYY-MM-DD
	Reference  string
	CreatedAt  time.Time
}

// ListLegalHolds lists the active holds, then the ended ones; at most 200.
func (s *Service) ListLegalHolds(ctx context.Context, c auth.AdminClaims) ([]LegalHold, error) {
	if _, err := s.caller(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.q.AdminListLegalHolds(ctx)
	if err != nil {
		return nil, fmt.Errorf("yasal bekletmeler: %w", err)
	}
	out := make([]LegalHold, len(rows))
	ids := make([]pgtype.UUID, len(rows))
	at := make(map[id.ID]int, len(rows))
	for i, r := range rows {
		h := LegalHold{
			ID: idOf(r.ID), TargetType: r.TargetType, Target: idOf(r.TargetID), Tayfa: idOf(r.TayfaID),
			TayfaName: r.TayfaName.String, Report: idOf(r.ReportID), Category: r.Category, Source: r.Source,
			CreatedAt: timeOf(r.CreatedAt), ExpiresAt: timeOf(r.ExpiresAt), EndedAt: timeOf(r.ReleasedAt),
			ReleaseKind: r.ReleaseKind.String, Notices: []LegalHoldNotice{},
		}
		out[i], ids[i], at[h.ID] = h, r.ID, i
	}
	if len(rows) == 0 {
		return out, nil
	}
	notices, err := s.q.AdminListLegalHoldNotices(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("yetkili makam kayıtları: %w", err)
	}
	for _, n := range notices {
		i, ok := at[idOf(n.HoldID)]
		if !ok {
			continue
		}
		out[i].Notices = append(out[i].Notices, LegalHoldNotice{
			ID: idOf(n.ID), Kind: n.Kind, Authority: n.Authority, OccurredOn: n.OccurredOn.Time.Format(dateLayout),
			Reference: n.Reference.String, CreatedAt: timeOf(n.CreatedAt),
		})
	}
	return out, nil
}

// PlaceLegalHold holds the target of report or the whole tayfa (exactly one
// of them is set) for days days (0: the configured default). When the
// target is already held it returns that hold and false.
func (s *Service) PlaceLegalHold(ctx context.Context, c auth.AdminClaims, report, tayfa id.ID, category string, days int, reason string) (id.ID, bool, error) {
	if (report == id.ID{}) == (tayfa == id.ID{}) {
		return id.ID{}, false, problem("report_id", "şikâyet ya da tayfa seçilmeli (yalnızca biri)")
	}
	if !legalhold.ValidCategory(category) {
		return id.ID{}, false, problem("category", "kategori seçilmeli")
	}
	if days == 0 {
		days = s.cfg.LegalHoldDays
	}
	if !legalhold.ValidDays(days) {
		return id.ID{}, false, problem("days", "süre 1 ile 3650 gün arasında olmalı")
	}
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return id.ID{}, false, err
	}
	now := s.now()
	var holdID id.ID
	var created bool
	err = pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var h legalhold.Hold
		var err error
		if report != (id.ID{}) {
			h, err = legalhold.ForReport(ctx, q, report)
			if errors.Is(err, legalhold.ErrNotFound) {
				return problem("report_id", "şikâyet bulunamadı")
			}
		} else {
			h, err = legalhold.ForTayfa(ctx, q, tayfa)
			if errors.Is(err, legalhold.ErrNotFound) {
				return problem("tayfa_id", "tayfa bulunamadı")
			}
		}
		if err != nil {
			return err
		}
		if holdID, created, err = legalhold.Place(ctx, q, h, category, legalhold.SourcePanel, now, days); err != nil {
			return err
		}
		if !created {
			return nil
		}
		return holdAudit(ctx, q, cl, ActionHoldPlace, holdID, h.Tayfa, h.Report, reason, map[string]string{
			"held_type": h.TargetType, "held_id": h.Target.String(), "category": category,
			"expires_on": legalhold.Expiry(now, days).Format(dateLayout),
		})
	})
	if err != nil {
		return id.ID{}, false, err
	}
	return holdID, created, nil
}

// ExtendLegalHold sets an active hold's end to days days from now.
func (s *Service) ExtendLegalHold(ctx context.Context, c auth.AdminClaims, hold id.ID, days int, reason string) error {
	if !legalhold.ValidDays(days) {
		return problem("days", "süre 1 ile 3650 gün arasında olmalı")
	}
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	now := s.now()
	return s.activeHold(ctx, hold, func(q *store.Queries, h store.LockLegalHoldRow) error {
		expires := legalhold.Expiry(now, days)
		n, err := q.ExtendLegalHold(ctx, store.ExtendLegalHoldParams{ID: hold.PG(), ExpiresAt: ts(expires)})
		if err != nil {
			return dbProblem(err, "days")
		}
		if n != 1 {
			return problem("hold_id", "açık yasal bekletme yok")
		}
		return holdAudit(ctx, q, cl, ActionHoldExtend, hold, idOf(h.TayfaID), idOf(h.ReportID), reason,
			map[string]string{"expires_on": expires.Format(dateLayout)})
	})
}

// ReleaseLegalHold ends an active hold.
func (s *Service) ReleaseLegalHold(ctx context.Context, c auth.AdminClaims, hold id.ID, reason string) error {
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	now := s.now()
	return s.activeHold(ctx, hold, func(q *store.Queries, h store.LockLegalHoldRow) error {
		n, err := q.ReleaseLegalHold(ctx, store.ReleaseLegalHoldParams{ID: hold.PG(), Now: ts(now)})
		if err != nil {
			return fmt.Errorf("yasal bekletmeyi kaldırma: %w", err)
		}
		if n != 1 {
			return problem("hold_id", "açık yasal bekletme yok")
		}
		return holdAudit(ctx, q, cl, ActionHoldRelease, hold, idOf(h.TayfaID), idOf(h.ReportID), reason, nil)
	})
}

// NoticeInput is a record of a report to, a request from or a delivery to
// an authority.
type NoticeInput struct {
	Kind       string
	Authority  string
	OccurredOn string // YYYY-MM-DD
	Reference  string
}

// AddLegalHoldNotice records a notice on a hold, active or ended.
func (s *Service) AddLegalHoldNotice(ctx context.Context, c auth.AdminClaims, hold id.ID, in NoticeInput, reason string) error {
	if !legalhold.ValidNoticeKind(in.Kind) {
		return problem("kind", "kayıt türü seçilmeli")
	}
	if !legalhold.ValidAuthority(in.Authority) {
		return problem("authority", "kurum seçilmeli")
	}
	now := s.now()
	day, err := time.Parse(dateLayout, in.OccurredOn)
	if err != nil || day.After(now) || day.Before(now.Add(-noticeLookback)) {
		return problem("occurred_on", "tarih YYYY-AA-GG biçiminde, bugün ya da geçmişte (en fazla 10 yıl) olmalı")
	}
	ref, ok := cleanReference(in.Reference)
	if !ok {
		return problem("reference", "başvuru numarası en fazla 100 karakter ve tek satır olmalı")
	}
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		h, err := q.LockLegalHold(ctx, hold.PG())
		if err != nil {
			return notFound(err, problem("hold_id", "yasal bekletme yok"))
		}
		p := store.InsertLegalHoldNoticeParams{
			ID: id.New().PG(), HoldID: hold.PG(), Kind: in.Kind, Authority: in.Authority,
			OccurredOn: pgtype.Date{Time: day, Valid: true}, Now: ts(now),
		}
		if ref != "" {
			p.Reference = pgtype.Text{String: ref, Valid: true}
		}
		if err := q.InsertLegalHoldNotice(ctx, p); err != nil {
			return dbProblem(err, "reference")
		}
		return holdAudit(ctx, q, cl, ActionHoldNotice, hold, idOf(h.TayfaID), idOf(h.ReportID), reason, map[string]string{
			"kind": in.Kind, "authority": in.Authority, "occurred_on": in.OccurredOn,
		})
	})
}

// activeHold runs fn in a transaction with the hold locked, if it is
// active.
func (s *Service) activeHold(ctx context.Context, hold id.ID, fn func(q *store.Queries, h store.LockLegalHoldRow) error) error {
	return pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		h, err := q.LockLegalHold(ctx, hold.PG())
		if err != nil {
			return notFound(err, problem("hold_id", "açık yasal bekletme yok"))
		}
		if h.ReleasedAt.Valid {
			return problem("hold_id", "açık yasal bekletme yok")
		}
		return fn(q, h)
	})
}

// holdAudit writes the platform audit entry of a hold action: about the
// hold's report, otherwise its tayfa. A hold with neither (both gone after
// it ended) cannot be recorded, so it cannot be changed.
func holdAudit(ctx context.Context, q *store.Queries, c Caller, action string, hold, tayfa, report id.ID, reason string, extra map[string]string) error {
	meta := map[string]string{"hold_id": hold.String()}
	for k, v := range extra {
		meta[k] = v
	}
	switch {
	case report != (id.ID{}):
		return audit(ctx, q, c, tayfa, action, "report", report, reason, meta)
	case tayfa != (id.ID{}):
		return audit(ctx, q, c, tayfa, action, "tayfa", tayfa, reason, meta)
	}
	return problem("hold_id", "bekletmenin şikâyeti ve tayfası artık yok")
}

// cleanReference trims a notice's reference and checks it: at most
// noticeReferenceMax characters, no control characters.
func cleanReference(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > noticeReferenceMax {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }
