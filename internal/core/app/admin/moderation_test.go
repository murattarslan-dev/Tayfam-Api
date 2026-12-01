package admin

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/tayfa"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// problemField returns the field of a *ProblemError, "" otherwise.
func problemField(err error) string {
	var p *ProblemError
	if errors.As(err, &p) {
		return p.Field
	}
	return ""
}

// TestModerationTerms (issue #372, ADR-0047): terms are stored normalized,
// added and removed with a reason and a recent sign-in, and the audit
// entry names the term's ID, never the term.
func TestModerationTerms(t *testing.T) {
	e := setup(t)
	is(t, "gerekçesiz", e.svc.AddModerationTerm(ctx, e.claims, "Portakal", "word", "other", "kısa"), apperr.ErrReasonRequired)
	old := e.claims
	old.AuthTime = e.now.Add(-time.Hour)
	is(t, "eski giriş", e.svc.AddModerationTerm(ctx, old, "Portakal", "word", "other", reason), apperr.ErrReauthenticationRequired)
	for _, c := range []struct{ term, match, category, field string }{
		{"a", "word", "other", "term"},
		{"日本", "word", "other", "term"},
		{"Portakal", "regex", "other", "match"},
		{"Portakal", "word", "x", "category"},
	} {
		if f := problemField(e.svc.AddModerationTerm(ctx, e.claims, c.term, c.match, c.category, reason)); f != c.field {
			t.Errorf("%+v: alan %q", c, f)
		}
	}

	must(t, e.svc.AddModerationTerm(ctx, e.claims, " P0RTAKAL ", "word", "other", reason))
	if f := problemField(e.svc.AddModerationTerm(ctx, e.claims, "portakal", "word", "drugs", reason)); f != "term" {
		t.Fatalf("aynı terim ikinci kez: %q", f)
	}
	must(t, e.svc.AddModerationTerm(ctx, e.claims, "portakal", "contains", "drugs", reason))
	terms, err := e.svc.ListModerationTerms(ctx, e.claims)
	must(t, err)
	if len(terms) != 2 || terms[0].Term != "portakal" || terms[0].Category != "drugs" || terms[1].Match != "word" {
		t.Fatalf("liste = %+v", terms)
	}

	must(t, e.svc.RemoveModerationTerm(ctx, e.claims, terms[0].ID, reason))
	if f := problemField(e.svc.RemoveModerationTerm(ctx, e.claims, terms[0].ID, reason)); f != "term_id" {
		t.Fatalf("listede olmayan terim: %q", f)
	}

	a := e.audits(t)
	if len(a) != 3 || a[0]["action"] != ActionTermAdd || a[2]["action"] != ActionTermRemove ||
		a[0]["target_type"] != "moderation_term" || a[2]["target_id"] != terms[0].ID.String() {
		t.Fatalf("denetim olayları = %v", a)
	}
	for _, m := range a {
		for k, v := range m {
			if v == "portakal" {
				t.Fatalf("terim denetim olayına yazıldı (%s)", k)
			}
		}
	}
}

// TestModerationFlags: a tayfa whose name matches is created (never
// refused) with an open flag; the queue shows its current text and the
// terms that match now; a decision closes it once.
func TestModerationFlags(t *testing.T) {
	e := setup(t)
	must(t, e.svc.AddModerationTerm(ctx, e.claims, "portakal", "word", "other", reason))
	owner := id.New()
	v, err := e.tayfas.Create(ctx, owner, tayfa.CreateInput{Name: "Portakal Bahçesi", ClientRequestID: id.New().String()})
	must(t, err)
	c := e.crew(t) // a tayfa without a match

	flags, err := e.svc.ListModerationFlags(ctx, e.claims)
	must(t, err)
	if len(flags) != 1 || flags[0].TayfaID != v.ID || flags[0].EventID != (id.ID{}) ||
		!slices.Equal(flags[0].Categories, []string{"other"}) || !slices.Equal(flags[0].MatchedTerms, []string{"portakal"}) ||
		flags[0].TayfaName != "Portakal Bahçesi" {
		t.Fatalf("kuyruk = %+v", flags)
	}

	if f := problemField(e.svc.DecideModerationFlag(ctx, e.claims, flags[0].ID, "maybe", reason)); f != "decision" {
		t.Fatalf("geçersiz karar: %q", f)
	}
	is(t, "gerekçesiz", e.svc.DecideModerationFlag(ctx, e.claims, flags[0].ID, FlagCleared, "kısa"), apperr.ErrReasonRequired)
	must(t, e.svc.DecideModerationFlag(ctx, e.claims, flags[0].ID, FlagCleared, reason))
	if f := problemField(e.svc.DecideModerationFlag(ctx, e.claims, flags[0].ID, FlagActioned, reason)); f != "flag_id" {
		t.Fatalf("kapalı işarete ikinci karar: %q", f)
	}
	if f := problemField(e.svc.DecideModerationFlag(ctx, e.claims, id.New(), FlagActioned, reason)); f != "flag_id" {
		t.Fatalf("bilinmeyen işaret: %q", f)
	}
	if flags, _ := e.svc.ListModerationFlags(ctx, e.claims); len(flags) != 0 {
		t.Fatalf("kapanan işaret kuyrukta: %+v", flags)
	}
	a := e.audits(t)
	last := a[len(a)-1]
	if last["action"] != ActionFlagCleared || last["target_type"] != "tayfa" || last["target_id"] != v.ID.String() || last["tayfa_id"] != v.ID.String() {
		t.Fatalf("karar denetim olayı = %v", last)
	}

	// An edit of another setting does not flag the cleared name again;
	// writing the description does.
	_, err = e.tayfas.Update(ctx, owner, v.ID, tayfa.UpdateInput{Fields: []string{tayfa.FieldJoinPolicy}, JoinPolicy: tayfa.JoinOpen})
	must(t, err)
	if n := e.count(t, `SELECT count(*) FROM moderation_flags WHERE tayfa_id = $1 AND status = 'open'`, v.ID.PG()); n != 0 {
		t.Fatalf("değişmeyen ad yeniden işaretlendi: %d", n)
	}
	_, err = e.tayfas.Update(ctx, owner, v.ID, tayfa.UpdateInput{Fields: []string{tayfa.FieldDescription}, Description: "portakal ve mandalina"})
	must(t, err)
	if n := e.count(t, `SELECT count(*) FROM moderation_flags WHERE tayfa_id = $1 AND status = 'open'`, v.ID.PG()); n != 1 {
		t.Fatalf("açıklama işaretlenmedi: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM moderation_flags WHERE tayfa_id = $1`, c.tayfa.PG()); n != 0 {
		t.Fatalf("eşleşmeyen tayfada işaret: %d", n)
	}
}
