package admin

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/moderation"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Metadata term check (issue #372; ADR-0012, ADR-0047): the term list and
// the review queue. The list's content never goes to a log or to the
// platform audit entry, which names the term's ID only (a flag decision's
// entry names the flag's tayfa); a validation problem never repeats the
// term either.

// Platform audit actions of the term check.
const (
	ActionTermAdd      = "moderation.term_add"
	ActionTermRemove   = "moderation.term_remove"
	ActionFlagCleared  = "moderation.flag_cleared"
	ActionFlagActioned = "moderation.flag_actioned"
)

// Flag decisions (moderation_flags.status).
const (
	FlagCleared  = "cleared"
	FlagActioned = "actioned"
)

// ModerationTerm is an entry of the term list.
type ModerationTerm struct {
	ID        id.ID
	Term      string // normalized
	Match     string
	Category  string
	CreatedAt time.Time
}

// ModerationFlag is an open flag with its target's current text.
type ModerationFlag struct {
	ID         id.ID
	TayfaID    id.ID
	EventID    id.ID // zero: the flag is about the tayfa
	Categories []string
	CreatedAt  time.Time
	UpdatedAt  time.Time

	TayfaName        string
	TayfaDescription string
	TayfaDeleted     bool
	TayfaSuspended   bool
	EventTitle       string
	EventDescription string
	EventDeleted     bool
	// MatchedTerms are the terms (normalized) that match the current text;
	// none when the text changed since the flag was opened.
	MatchedTerms []string
}

// ListModerationTerms returns the term list.
func (s *Service) ListModerationTerms(ctx context.Context, c auth.AdminClaims) ([]ModerationTerm, error) {
	if _, err := s.caller(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.q.AdminListModerationTerms(ctx)
	if err != nil {
		return nil, fmt.Errorf("kelime listesi: %w", err)
	}
	out := make([]ModerationTerm, len(rows))
	for i, r := range rows {
		out[i] = ModerationTerm{ID: idOf(r.ID), Term: r.Term, Match: r.Match, Category: r.Category, CreatedAt: timeOf(r.CreatedAt)}
	}
	return out, nil
}

// AddModerationTerm adds a term in its normalized form. A failed check is a
// *ProblemError that never repeats the term.
func (s *Service) AddModerationTerm(ctx context.Context, c auth.AdminClaims, term, match, category, reason string) error {
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	t, ok := moderation.NormalizeTerm(term)
	if !ok {
		return problem("term", "terim geçersiz: normalleştirildikten sonra 2–64 karakter, yalnızca a–z ve rakam olmalı")
	}
	if !moderation.ValidMatch(match) {
		return problem("match", "eşleşme türü seçilmeli")
	}
	if !moderation.ValidCategory(category) {
		return problem("category", "kategori seçilmeli")
	}
	termID := id.New()
	return pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.AdminInsertModerationTerm(ctx, store.AdminInsertModerationTermParams{
			ID: termID.PG(), Term: t, Match: match, Category: category,
		})
		if err != nil {
			return fmt.Errorf("terim yazılamadı: %w", err)
		}
		if n != 1 {
			return problem("term", "terim bu eşleşme türüyle zaten listede")
		}
		return audit(ctx, q, cl, id.ID{}, ActionTermAdd, "moderation_term", termID, reason, nil)
	})
}

// RemoveModerationTerm removes a term. Open flags stay open.
func (s *Service) RemoveModerationTerm(ctx context.Context, c auth.AdminClaims, term id.ID, reason string) error {
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.AdminDeleteModerationTerm(ctx, term.PG())
		if err != nil {
			return fmt.Errorf("terim silinemedi: %w", err)
		}
		if n != 1 {
			return problem("term_id", "terim listede yok")
		}
		return audit(ctx, q, cl, id.ID{}, ActionTermRemove, "moderation_term", term, reason, nil)
	})
}

// ListModerationFlags lists the open flags, oldest first, at most 200.
func (s *Service) ListModerationFlags(ctx context.Context, c auth.AdminClaims) ([]ModerationFlag, error) {
	if _, err := s.caller(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.q.AdminListModerationFlags(ctx)
	if err != nil {
		return nil, fmt.Errorf("işaret kuyruğu: %w", err)
	}
	if len(rows) == 0 {
		return []ModerationFlag{}, nil
	}
	termRows, err := s.q.ListModerationTerms(ctx)
	if err != nil {
		return nil, fmt.Errorf("kelime listesi: %w", err)
	}
	terms := make([]moderation.Term, len(termRows))
	for i, r := range termRows {
		terms[i] = moderation.Term{ID: idOf(r.ID), Term: r.Term, Match: r.Match, Category: r.Category}
	}
	out := make([]ModerationFlag, len(rows))
	for i, r := range rows {
		f := ModerationFlag{
			ID: idOf(r.ID), TayfaID: idOf(r.TayfaID), EventID: idOf(r.EventID), Categories: r.Categories,
			CreatedAt: timeOf(r.CreatedAt), UpdatedAt: timeOf(r.UpdatedAt),
			TayfaName: r.TayfaName, TayfaDescription: r.TayfaDescription.String,
			TayfaDeleted: r.TayfaDeletedAt.Valid, TayfaSuspended: r.TayfaSuspendedAt.Valid,
		}
		texts := []string{f.TayfaName, f.TayfaDescription}
		if r.EventID.Valid {
			f.EventTitle, f.EventDescription, f.EventDeleted = r.EventTitle.String, r.EventDescription.String, r.EventDeletedAt.Valid
			texts = []string{f.EventTitle, f.EventDescription}
		}
		f.MatchedTerms = []string{}
		for _, m := range moderation.Matches(terms, texts...) {
			f.MatchedTerms = append(f.MatchedTerms, m.Term)
		}
		out[i] = f
	}
	return out, nil
}

// DecideModerationFlag closes an open flag as FlagCleared or FlagActioned.
func (s *Service) DecideModerationFlag(ctx context.Context, c auth.AdminClaims, flag id.ID, decision, reason string) error {
	action := ""
	switch decision {
	case FlagCleared:
		action = ActionFlagCleared
	case FlagActioned:
		action = ActionFlagActioned
	default:
		return problem("decision", "karar seçilmeli")
	}
	cl, err := s.destructive(ctx, c, reason)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.cfg.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		f, err := q.AdminLockModerationFlag(ctx, flag.PG())
		if err != nil {
			return notFound(err, problem("flag_id", "açık işaret yok"))
		}
		if f.Status != "open" {
			return problem("flag_id", "açık işaret yok")
		}
		n, err := q.AdminDecideModerationFlag(ctx, store.AdminDecideModerationFlagParams{
			ID: flag.PG(), Status: decision, Now: ts(s.cfg.Now().UTC().Truncate(time.Microsecond)),
		})
		if err != nil {
			return fmt.Errorf("işaret kararı: %w", err)
		}
		if n != 1 {
			return problem("flag_id", "açık işaret yok")
		}
		// identity's audit log knows tayfas, not flags: the entry names the
		// flag's tayfa (platform_audit_logs_target_type).
		tf := idOf(f.TayfaID)
		return audit(ctx, q, cl, tf, action, "tayfa", tf, reason, nil)
	})
}
