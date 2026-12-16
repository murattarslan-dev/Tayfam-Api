package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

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

// ModerationText is one field of a flagged target's current text.
type ModerationText struct {
	Field string
	Text  string
}

// ModerationFlag is an open flag with its target's current text.
type ModerationFlag struct {
	ID         id.ID
	TargetType string // moderation.Target*
	TargetID   id.ID
	TayfaID    id.ID // zero for a garage vehicle
	EventID    id.ID // set for an event and an event's item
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
	// Texts is the target's current text, field by field (empty fields
	// left out); TargetDeleted is set when the target is deleted,
	// withdrawn or gone.
	Texts         []ModerationText
	TargetDeleted bool
	// OwnerID is a garage vehicle's owner.
	OwnerID id.ID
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

// ListModerationFlags lists the open flags, oldest first, at most 200,
// each with its target's current text. As for a reported item, the panel
// sees the flagged item's text only (ADR-0047 "Ek: ikinci aşama").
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
	items, err := s.targetTexts(ctx, rows)
	if err != nil {
		return nil, err
	}
	out := make([]ModerationFlag, len(rows))
	for i, r := range rows {
		f := ModerationFlag{
			ID: idOf(r.ID), TargetType: r.TargetType, TargetID: idOf(r.TargetID),
			TayfaID: idOf(r.TayfaID), EventID: idOf(r.EventID), Categories: r.Categories,
			CreatedAt: timeOf(r.CreatedAt), UpdatedAt: timeOf(r.UpdatedAt),
			TayfaName: r.TayfaName.String, TayfaDescription: r.TayfaDescription.String,
			TayfaDeleted: r.TayfaDeletedAt.Valid, TayfaSuspended: r.TayfaSuspendedAt.Valid,
			EventTitle: r.EventTitle.String, EventDescription: r.EventDescription.String,
			EventDeleted: r.EventDeletedAt.Valid,
		}
		switch f.TargetType {
		case moderation.TargetTayfa:
			f.Texts = texts("name", f.TayfaName, "description", f.TayfaDescription)
			f.TargetDeleted = f.TayfaDeleted
		case moderation.TargetEvent:
			f.Texts = texts("title", f.EventTitle, "description", f.EventDescription)
			f.TargetDeleted = f.EventDeleted
		default:
			it, ok := items[targetKey{f.TargetType, f.TargetID}]
			f.Texts, f.OwnerID = it.texts, it.owner
			f.TargetDeleted = !ok || it.deleted
		}
		if f.Texts == nil {
			f.Texts = []ModerationText{}
		}
		all := make([]string, len(f.Texts))
		for j, t := range f.Texts {
			all[j] = t.Text
		}
		f.MatchedTerms = []string{}
		for _, m := range moderation.Matches(terms, all...) {
			f.MatchedTerms = append(f.MatchedTerms, m.Term)
		}
		out[i] = f
	}
	return out, nil
}

// texts pairs fields and texts, leaving empty texts out.
func texts(pairs ...string) []ModerationText {
	var out []ModerationText
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			out = append(out, ModerationText{Field: pairs[i], Text: pairs[i+1]})
		}
	}
	return out
}

type targetKey struct {
	kind string
	id   id.ID
}

type targetItem struct {
	texts   []ModerationText
	deleted bool
	owner   id.ID
}

// targetTexts reads the current text of the second stage's (and T-59's) targets in
// rows; a target without rows is gone.
func (s *Service) targetTexts(ctx context.Context, rows []store.AdminListModerationFlagsRow) (map[targetKey]targetItem, error) {
	var p store.AdminModerationTargetTextsParams
	lists := map[string]*[]pgtype.UUID{
		moderation.TargetQuestion:        &p.QuestionIds,
		moderation.TargetAnswer:          &p.AnswerIds,
		moderation.TargetLibraryItem:     &p.LibraryItemIds,
		moderation.TargetMaterial:        &p.MaterialIds,
		moderation.TargetGarageVehicle:   &p.GarageVehicleIds,
		moderation.TargetEventGuest:      &p.EventGuestIds,
		moderation.TargetEventVoteOption: &p.EventVoteOptionIds,
		moderation.TargetEventQuestion:   &p.EventQuestionIds,
		moderation.TargetDailyItem:       &p.DailyItemIds,
		moderation.TargetHomeCountdown:   &p.HomeCountdownIds,
		moderation.TargetPoll:            &p.PollIds,
		moderation.TargetTag:             &p.TagIds,
	}
	for _, l := range lists {
		*l = []pgtype.UUID{}
	}
	found := false
	for _, r := range rows {
		if l, ok := lists[r.TargetType]; ok {
			*l = append(*l, r.TargetID)
			found = true
		}
	}
	out := map[targetKey]targetItem{}
	if !found {
		return out, nil
	}
	trs, err := s.q.AdminModerationTargetTexts(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("işaretli içerik: %w", err)
	}
	for _, t := range trs {
		k := targetKey{t.TargetType, idOf(t.TargetID)}
		it := out[k]
		if t.Body != "" {
			it.texts = append(it.texts, ModerationText{Field: t.Field, Text: t.Body})
		}
		it.deleted = it.deleted || t.Deleted
		if t.OwnerID.Valid {
			it.owner = idOf(t.OwnerID)
		}
		out[k] = it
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
		// identity's audit log knows tayfas and users, not flags or items
		// (platform_audit_logs_target_type): the entry names the flag's
		// tayfa; a garage vehicle's flag has none and names the vehicle's
		// owner, or nothing once the vehicle is purged.
		if f.TayfaID.Valid {
			tf := idOf(f.TayfaID)
			return audit(ctx, q, cl, tf, action, "tayfa", tf, reason, nil)
		}
		owner, err := q.AdminGarageVehicleOwner(ctx, f.TargetID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return audit(ctx, q, cl, id.ID{}, action, "", id.ID{}, reason, nil)
		case err != nil:
			return fmt.Errorf("garaj aracı: %w", err)
		}
		u := idOf(owner)
		return audit(ctx, q, cl, id.ID{}, action, "user", u, reason, map[string]string{"user_id": u.String()})
	})
}
