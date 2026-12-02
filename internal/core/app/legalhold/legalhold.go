// Package legalhold places legal holds (ADR-0012 "Delil dondurma",
// ADR-0049; issue #378; project doc 06-moderasyon §5).
//
// A hold keeps its target — a tayfa, a piece of content or a report —
// from being deleted for good while it is active: the 30-day purge, the
// hard deletions of an account deletion, the file deletion queue and the
// one-year report retention all skip it (legal_hold_blocks in migration
// 00074). The content stays where it is; it is hidden the usual way
// (removed by the platform panel's report decision), and a soft delete by
// its author no longer leads to its purge.
//
// A hold names its tayfa (the purge of the tayfa would take the content
// along) and the parent that would take it along by cascade (an answer's
// question; a log entry's, album photo's or event question's event).
// Reports about something core does not hold (a direct or channel message,
// a user) hold the report itself: the evidence is in the report (the
// reporter's evidence text, the channel message's copy).
//
// A hold keeps no person and no text: the platform administrator who
// placed it and the written reason are in the platform audit log. Holds
// end on their own when they expire (jobs) and are deleted EndedRetention
// after they ended.
package legalhold

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Retention.
const (
	// DefaultDays is how long a hold lasts unless configured otherwise
	// (LEGAL_HOLD_DAYS) or chosen on the panel. No legal advice was taken
	// (platform owner, 2026-12-01): a year covers the usual time an
	// authority takes to ask, and the panel can extend it.
	DefaultDays = 365
	// MinDays and MaxDays bound a hold's length in days.
	MinDays = 1
	MaxDays = 3650
	// EndedRetention: an ended hold and its notice records are deleted
	// this long after it ended.
	EndedRetention = 365 * 24 * time.Hour
)

// Target types (legal_holds.target_type).
const (
	TargetTayfa  = "tayfa"
	TargetReport = "report"
)

// contentTypes are the report target types whose row core can hold; the
// same names as reports.target_type.
var contentTypes = map[string]bool{
	"announcement": true, "event": true, "question": true, "answer": true, "poll": true,
	"log_entry": true, "event_photo": true, "event_question": true, "daily_item": true,
	"library_item": true, "material": true, "garage_vehicle": true,
}

// Categories (legal_holds.category).
const (
	CategoryChildSafety      = "child_safety"
	CategoryViolence         = "violence"
	CategoryCrime            = "crime"
	CategoryAuthorityRequest = "authority_request"
	CategoryOther            = "other"
)

// ValidCategory reports whether c is a category.
func ValidCategory(c string) bool {
	switch c {
	case CategoryChildSafety, CategoryViolence, CategoryCrime, CategoryAuthorityRequest, CategoryOther:
		return true
	}
	return false
}

// Sources (legal_holds.source).
const (
	SourceReport = "report" // placed when the report was filed
	SourcePanel  = "panel"
)

// Release kinds (legal_holds.release_kind).
const (
	ReleasePanel   = "panel"
	ReleaseExpired = "expired"
)

// Notice kinds (legal_hold_notices.kind).
const (
	NoticeReport   = "report"   // the platform reported to an authority
	NoticeRequest  = "request"  // an authority's written request came in
	NoticeDelivery = "delivery" // the requested data was handed over
)

// Authorities (legal_hold_notices.authority).
const (
	AuthorityEmergency   = "emergency" // 112
	AuthorityBTK         = "btk"       // İhbar Web, Alo 141
	AuthorityProsecutor  = "prosecutor"
	AuthorityPolice      = "police"
	AuthorityGendarmerie = "gendarmerie"
	AuthorityCourt       = "court"
	AuthorityOther       = "other"
)

// ValidNoticeKind reports whether k is a notice kind.
func ValidNoticeKind(k string) bool {
	return k == NoticeReport || k == NoticeRequest || k == NoticeDelivery
}

// ValidAuthority reports whether a is an authority.
func ValidAuthority(a string) bool {
	switch a {
	case AuthorityEmergency, AuthorityBTK, AuthorityProsecutor, AuthorityPolice, AuthorityGendarmerie,
		AuthorityCourt, AuthorityOther:
		return true
	}
	return false
}

// AutoCategory returns the category of the hold placed at once when a
// report with this reason is filed (ADR-0012: child safety and a real
// threat of violence), and false for every other reason: suspected crimes
// (drugs, illegal trade, gambling) are held from the panel after a look.
func AutoCategory(reason string) (string, bool) {
	switch reason {
	case "child_safety":
		return CategoryChildSafety, true
	case "violence":
		return CategoryViolence, true
	}
	return "", false
}

// ErrNotFound: the report or tayfa to hold does not exist.
var ErrNotFound = errors.New("bekletilecek kayıt yok")

// Hold is what a new hold covers.
type Hold struct {
	TargetType string
	Target     id.ID
	Tayfa      id.ID // zero: none
	Parent     id.ID // zero: none
	Report     id.ID // zero: none
}

// ForReport returns the hold of a report's target: the content when core
// still has its row, the tayfa for a report about a tayfa, otherwise the
// report itself. The report is linked either way, so it is kept too.
func ForReport(ctx context.Context, q *store.Queries, report id.ID) (Hold, error) {
	r, err := q.LegalHoldReport(ctx, report.PG())
	if errors.Is(err, pgx.ErrNoRows) {
		return Hold{}, ErrNotFound
	}
	if err != nil {
		return Hold{}, fmt.Errorf("şikâyet: %w", err)
	}
	tayfa := pgID(r.TayfaID)
	switch {
	case r.TargetType == TargetTayfa:
		return Hold{TargetType: TargetTayfa, Target: tayfa, Tayfa: tayfa, Report: report}, nil
	case contentTypes[r.TargetType]:
		c, err := q.LegalHoldContent(ctx, store.LegalHoldContentParams{ID: r.TargetID, TargetType: r.TargetType})
		if err == nil {
			h := Hold{TargetType: r.TargetType, Target: pgID(r.TargetID), Tayfa: pgID(c.TayfaID), Parent: pgID(c.ParentID), Report: report}
			if h.Tayfa == (id.ID{}) {
				h.Tayfa = tayfa
			}
			return h, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Hold{}, fmt.Errorf("şikâyet edilen içerik: %w", err)
		}
		// Gone for good already: the report is what is left.
	}
	return Hold{TargetType: TargetReport, Target: report, Tayfa: tayfa, Report: report}, nil
}

// ForTayfa returns the hold of a whole tayfa.
func ForTayfa(ctx context.Context, q *store.Queries, tayfa id.ID) (Hold, error) {
	ok, err := q.LegalHoldTayfaExists(ctx, tayfa.PG())
	if err != nil {
		return Hold{}, fmt.Errorf("tayfa: %w", err)
	}
	if !ok {
		return Hold{}, ErrNotFound
	}
	return Hold{TargetType: TargetTayfa, Target: tayfa, Tayfa: tayfa}, nil
}

// Place opens h for days days from now and returns its ID and true. When
// the target already has an active hold, it returns that hold's ID and
// false and changes nothing.
func Place(ctx context.Context, q *store.Queries, h Hold, category, source string, now time.Time, days int) (id.ID, bool, error) {
	holdID := id.New()
	rows, err := q.InsertLegalHold(ctx, store.InsertLegalHoldParams{
		ID: holdID.PG(), TargetType: h.TargetType, TargetID: h.Target.PG(),
		TayfaID: optional(h.Tayfa), ParentID: optional(h.Parent), ReportID: optional(h.Report),
		Category: category, Source: source, Now: ts(now), ExpiresAt: ts(Expiry(now, days)),
	})
	if err != nil {
		return id.ID{}, false, fmt.Errorf("yasal bekletme: %w", err)
	}
	if len(rows) == 1 {
		return holdID, true, nil
	}
	existing, err := q.ActiveLegalHoldOf(ctx, h.Target.PG())
	if err != nil {
		return id.ID{}, false, fmt.Errorf("açık yasal bekletme: %w", err)
	}
	return pgID(existing), false, nil
}

// Expiry is the end of a hold of days days that starts at now.
func Expiry(now time.Time, days int) time.Time {
	return now.Add(time.Duration(days) * 24 * time.Hour)
}

// ValidDays reports whether days is an acceptable hold length.
func ValidDays(days int) bool { return days >= MinDays && days <= MaxDays }

func optional(v id.ID) pgtype.UUID {
	if v == (id.ID{}) {
		return pgtype.UUID{}
	}
	return v.PG()
}

func pgID(u pgtype.UUID) id.ID {
	if !u.Valid {
		return id.ID{}
	}
	v, _ := id.FromPG(u)
	return v
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
