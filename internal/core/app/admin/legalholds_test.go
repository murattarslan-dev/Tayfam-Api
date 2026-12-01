package admin

import (
	"testing"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/announcement"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/legalhold"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// TestLegalHolds (issue #378, ADR-0049): a hold is placed from a report
// (on the reported content) or on a tayfa, with a reason and a recent
// sign-in; a second hold on the same target returns the first; it can be
// extended, released once, and carries authority notices. Audit entries
// name the report (or the tayfa) and the hold's ID, never the reference.
func TestLegalHolds(t *testing.T) {
	e := setup(t)
	c := e.crew(t)
	ann, err := e.ann.Create(ctx, c.admin, c.tayfa, announcement.CreateInput{Title: "Şikâyet edilen", ClientRequestID: id.New().String()})
	must(t, err)
	rep := e.escalate(t, c.tayfa.PG(), "announcement", ann.ID, c.admin, c.mod, "drugs", "normal")

	_, _, err = e.svc.PlaceLegalHold(ctx, e.claims, rep, id.ID{}, legalhold.CategoryCrime, 0, "kısa")
	is(t, "gerekçesiz", err, apperr.ErrReasonRequired)
	old := e.claims
	old.AuthTime = e.now.Add(-time.Hour)
	_, _, err = e.svc.PlaceLegalHold(ctx, old, rep, id.ID{}, legalhold.CategoryCrime, 0, reason)
	is(t, "eski giriş", err, apperr.ErrReauthenticationRequired)
	for _, x := range []struct {
		report, tayfa id.ID
		category      string
		days          int
		field         string
	}{
		{id.ID{}, id.ID{}, legalhold.CategoryCrime, 0, "report_id"},
		{rep, c.tayfa, legalhold.CategoryCrime, 0, "report_id"},
		{rep, id.ID{}, "x", 0, "category"},
		{rep, id.ID{}, legalhold.CategoryCrime, 3651, "days"},
		{id.New(), id.ID{}, legalhold.CategoryCrime, 0, "report_id"},
		{id.ID{}, id.New(), legalhold.CategoryCrime, 0, "tayfa_id"},
	} {
		_, _, err := e.svc.PlaceLegalHold(ctx, e.claims, x.report, x.tayfa, x.category, x.days, reason)
		if f := problemField(err); f != x.field {
			t.Errorf("%+v: alan %q (%v)", x, f, err)
		}
	}

	hold, created, err := e.svc.PlaceLegalHold(ctx, e.claims, rep, id.ID{}, legalhold.CategoryCrime, 0, reason)
	must(t, err)
	if !created {
		t.Fatal("bekletme açılmadı")
	}
	again, created, err := e.svc.PlaceLegalHold(ctx, e.claims, rep, id.ID{}, legalhold.CategoryOther, 10, reason)
	must(t, err)
	if created || again != hold {
		t.Fatalf("ikinci bekletme: %v %v", again, created)
	}
	whole, _, err := e.svc.PlaceLegalHold(ctx, e.claims, id.ID{}, c.tayfa, legalhold.CategoryAuthorityRequest, 30, reason)
	must(t, err)

	holds, err := e.svc.ListLegalHolds(ctx, e.claims)
	must(t, err)
	if len(holds) != 2 || holds[0].ID != whole || holds[1].ID != hold {
		t.Fatalf("liste = %+v", holds)
	}
	h := holds[1]
	if h.TargetType != "announcement" || h.Target != ann.ID || h.Tayfa != c.tayfa || h.Report != rep ||
		h.Category != legalhold.CategoryCrime || h.Source != legalhold.SourcePanel ||
		!h.ExpiresAt.Equal(e.now.Add(legalhold.DefaultDays*24*time.Hour)) || !h.EndedAt.IsZero() {
		t.Fatalf("bekletme = %+v", h)
	}
	if holds[0].TargetType != legalhold.TargetTayfa || holds[0].Target != c.tayfa || holds[0].Report != (id.ID{}) {
		t.Fatalf("tayfa bekletmesi = %+v", holds[0])
	}

	if f := problemField(e.svc.ExtendLegalHold(ctx, e.claims, hold, 0, reason)); f != "days" {
		t.Fatalf("geçersiz süre: %q", f)
	}
	must(t, e.svc.ExtendLegalHold(ctx, e.claims, hold, 730, reason))

	for _, x := range []struct {
		in    NoticeInput
		field string
	}{
		{NoticeInput{Kind: "x", Authority: legalhold.AuthorityBTK, OccurredOn: "2026-01-02"}, "kind"},
		{NoticeInput{Kind: legalhold.NoticeReport, Authority: "x", OccurredOn: "2026-01-02"}, "authority"},
		{NoticeInput{Kind: legalhold.NoticeReport, Authority: legalhold.AuthorityBTK, OccurredOn: "02.01.2026"}, "occurred_on"},
		{NoticeInput{Kind: legalhold.NoticeReport, Authority: legalhold.AuthorityBTK, OccurredOn: e.now.Add(48 * time.Hour).Format(time.DateOnly)}, "occurred_on"},
		{NoticeInput{Kind: legalhold.NoticeReport, Authority: legalhold.AuthorityBTK, OccurredOn: "2026-01-02", Reference: "a\nb"}, "reference"},
	} {
		if f := problemField(e.svc.AddLegalHoldNotice(ctx, e.claims, hold, x.in, reason)); f != x.field {
			t.Errorf("%+v: alan %q", x.in, f)
		}
	}
	day := e.now.Format(time.DateOnly)
	must(t, e.svc.AddLegalHoldNotice(ctx, e.claims, hold, NoticeInput{
		Kind: legalhold.NoticeReport, Authority: legalhold.AuthorityProsecutor, OccurredOn: day, Reference: " 2026/123 Soruşturma ",
	}, reason))
	if f := problemField(e.svc.AddLegalHoldNotice(ctx, e.claims, id.New(), NoticeInput{
		Kind: legalhold.NoticeReport, Authority: legalhold.AuthorityBTK, OccurredOn: day,
	}, reason)); f != "hold_id" {
		t.Fatalf("bilinmeyen bekletme: %q", f)
	}

	must(t, e.svc.ReleaseLegalHold(ctx, e.claims, hold, reason))
	if f := problemField(e.svc.ReleaseLegalHold(ctx, e.claims, hold, reason)); f != "hold_id" {
		t.Fatalf("ikinci kaldırma: %q", f)
	}
	if f := problemField(e.svc.ExtendLegalHold(ctx, e.claims, hold, 10, reason)); f != "hold_id" {
		t.Fatalf("biten bekletmeyi uzatma: %q", f)
	}
	// A notice can still be recorded on an ended hold (a late request).
	must(t, e.svc.AddLegalHoldNotice(ctx, e.claims, hold, NoticeInput{
		Kind: legalhold.NoticeRequest, Authority: legalhold.AuthorityCourt, OccurredOn: day,
	}, reason))

	holds, err = e.svc.ListLegalHolds(ctx, e.claims)
	must(t, err)
	if len(holds) != 2 || holds[1].ID != hold || holds[1].EndedAt.IsZero() || holds[1].ReleaseKind != legalhold.ReleasePanel ||
		len(holds[1].Notices) != 2 || holds[1].Notices[0].Reference != "2026/123 Soruşturma" ||
		holds[1].Notices[0].OccurredOn != day || holds[1].Notices[1].Authority != legalhold.AuthorityCourt {
		t.Fatalf("liste = %+v", holds)
	}

	a := e.audits(t)
	want := []string{ActionHoldPlace, ActionHoldPlace, ActionHoldExtend, ActionHoldNotice, ActionHoldRelease, ActionHoldNotice}
	if len(a) != len(want) {
		t.Fatalf("denetim olayları = %v", a)
	}
	for i, m := range a {
		if m["action"] != want[i] {
			t.Errorf("%d. olay %q, beklenen %q", i, m["action"], want[i])
		}
		for k, v := range m {
			if v == "2026/123 Soruşturma" {
				t.Errorf("başvuru numarası denetim olayına yazıldı (%s)", k)
			}
		}
	}
	if a[0]["target_type"] != "report" || a[0]["target_id"] != rep.String() || a[0]["hold_id"] != hold.String() ||
		a[0]["category"] != legalhold.CategoryCrime || a[0]["tayfa_id"] != c.tayfa.String() {
		t.Errorf("koyma olayı = %v", a[0])
	}
	if a[1]["target_type"] != "tayfa" || a[1]["target_id"] != c.tayfa.String() || a[1]["hold_id"] != whole.String() {
		t.Errorf("tayfa bekletme olayı = %v", a[1])
	}
	if a[3]["authority"] != legalhold.AuthorityProsecutor || a[3]["kind"] != legalhold.NoticeReport || a[3]["occurred_on"] != day {
		t.Errorf("makam kaydı olayı = %v", a[3])
	}
}
