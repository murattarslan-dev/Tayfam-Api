package admin

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/moderation"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/tayfa"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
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
		flags[0].TargetType != moderation.TargetTayfa || flags[0].TargetID != v.ID ||
		!slices.Equal(flags[0].Texts, []ModerationText{{"name", "Portakal Bahçesi"}}) ||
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

// TestModerationFlagTargets (ADR-0047 "Ek: ikinci aşama"): the queue shows
// the second stage's targets with their current text, field by field, as
// for a reported item; a garage vehicle has no tayfa and shows its owner; a
// purged target is listed without text so it can be closed. Deciding a
// garage vehicle's flag names its owner in the audit entry.
func TestModerationFlagTargets(t *testing.T) {
	e := setup(t)
	must(t, e.svc.AddModerationTerm(ctx, e.claims, "portakal", "word", "other", reason))
	c := e.crew(t)
	q := store.New(e.pool)
	fixture := func(sql string, args ...any) {
		t.Helper()
		_, err := e.super.Exec(ctx, sql, args...)
		must(t, err)
	}
	owner, vehicle, item, gone := id.New(), id.New(), id.New(), id.New()
	fixture(`INSERT INTO garage_vehicles (id, owner_id, make, note, client_request_id, created_at, updated_at)
		VALUES ($1, $2, 'Anadol', 'Portakal rengi', gen_random_uuid(), now(), now())`, vehicle.PG(), owner.PG())
	fixture(`INSERT INTO tayfa_daily_items (id, tayfa_id, body, attribution, position, client_request_id, created_at, updated_at)
		VALUES ($1, $2, 'Bugün portakal günü', 'Bir üye', 0, gen_random_uuid(), now(), now())`, item.PG(), c.tayfa.PG())
	fixture(`INSERT INTO tayfa_home_widgets (tayfa_id, widget_key, enabled, position, config, updated_at)
		VALUES ($1, 'countdown', true, 9, '{"title": "Portakal şenliği", "at": "2027-01-01T00:00:00Z"}', now())
		ON CONFLICT (tayfa_id, widget_key) DO UPDATE SET config = EXCLUDED.config, enabled = true`, c.tayfa.PG())

	at := e.now
	for _, x := range []struct {
		target moderation.Target
		text   string
	}{
		{moderation.Target{Kind: moderation.TargetGarageVehicle, ID: vehicle}, "Portakal rengi"},
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetDailyItem, ID: item}, "Bugün portakal günü"},
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetHomeCountdown, ID: c.tayfa}, "Portakal şenliği"},
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetQuestion, ID: gone}, "portakal?"},
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetAnswer, ID: id.New()}, "elma"}, // no match
	} {
		at = at.Add(time.Second)
		must(t, moderation.Check(ctx, q, x.target, at, x.text))
	}

	flags, err := e.svc.ListModerationFlags(ctx, e.claims)
	must(t, err)
	if len(flags) != 4 {
		t.Fatalf("kuyruk = %+v", flags)
	}
	g, d, h, p := flags[0], flags[1], flags[2], flags[3]
	if g.TargetType != moderation.TargetGarageVehicle || g.TargetID != vehicle || g.TayfaID != (id.ID{}) || g.OwnerID != owner ||
		g.TargetDeleted || !slices.Equal(g.Texts, []ModerationText{{"make", "Anadol"}, {"note", "Portakal rengi"}}) ||
		!slices.Equal(g.MatchedTerms, []string{"portakal"}) {
		t.Fatalf("garaj aracı = %+v", g)
	}
	if d.TargetType != moderation.TargetDailyItem || d.TayfaID != c.tayfa || d.TayfaName == "" ||
		!slices.Equal(d.Texts, []ModerationText{{"body", "Bugün portakal günü"}, {"attribution", "Bir üye"}}) {
		t.Fatalf("günlük = %+v", d)
	}
	if h.TargetType != moderation.TargetHomeCountdown || h.TargetID != c.tayfa ||
		!slices.Equal(h.Texts, []ModerationText{{"title", "Portakal şenliği"}}) {
		t.Fatalf("geri sayım = %+v", h)
	}
	if p.TargetType != moderation.TargetQuestion || !p.TargetDeleted || len(p.Texts) != 0 || len(p.MatchedTerms) != 0 {
		t.Fatalf("kalıcı silinmiş hedef = %+v", p)
	}

	must(t, e.svc.DecideModerationFlag(ctx, e.claims, g.ID, FlagActioned, reason))
	must(t, e.svc.DecideModerationFlag(ctx, e.claims, d.ID, FlagCleared, reason))
	a := e.audits(t)
	ga, da := a[len(a)-2], a[len(a)-1]
	if ga["action"] != ActionFlagActioned || ga["target_type"] != "user" || ga["target_id"] != owner.String() || ga["tayfa_id"] != "" {
		t.Fatalf("garaj kararı denetim olayı = %v", ga)
	}
	if da["action"] != ActionFlagCleared || da["target_type"] != "tayfa" || da["target_id"] != c.tayfa.String() {
		t.Fatalf("günlük kararı denetim olayı = %v", da)
	}

	// A purged garage vehicle: the entry has no target.
	gone2 := id.New()
	must(t, moderation.Check(ctx, q, moderation.Target{Kind: moderation.TargetGarageVehicle, ID: gone2}, at, "portakal"))
	flags, err = e.svc.ListModerationFlags(ctx, e.claims)
	must(t, err)
	last := flags[len(flags)-1]
	if last.TargetID != gone2 || !last.TargetDeleted {
		t.Fatalf("silinmiş araç = %+v", last)
	}
	must(t, e.svc.DecideModerationFlag(ctx, e.claims, last.ID, FlagCleared, reason))
	a = e.audits(t)
	if m := a[len(a)-1]; m["target_type"] != "" || m["target_id"] != "" {
		t.Fatalf("hedefsiz denetim olayı = %v", m)
	}
}

// TestModerationFlagPollTag (T-59; ADR-0047 "Ek: anket seçenekleri ve
// Soru-Cevap etiketleri"): a tayfa poll's flag shows its options in order,
// a tag's flag its name; a deleted poll is marked, a purged tag is listed
// without text. Deciding names the flag's tayfa in the audit entry.
func TestModerationFlagPollTag(t *testing.T) {
	e := setup(t)
	must(t, e.svc.AddModerationTerm(ctx, e.claims, "portakal", "word", "other", reason))
	c := e.crew(t)
	q := store.New(e.pool)
	fixture := func(sql string, args ...any) {
		t.Helper()
		_, err := e.super.Exec(ctx, sql, args...)
		must(t, err)
	}
	poll, deleted, tag := id.New(), id.New(), id.New()
	// A poll and its options in one statement: a poll needs two options
	// by the end of its transaction. Written out of order: the panel shows
	// them by position.
	fixture(`WITH p AS (INSERT INTO polls (id, tayfa_id, question, created_at) VALUES ($1, $2, 'Ne yiyelim?', now() - interval '1 hour') RETURNING id)
		INSERT INTO poll_options (id, poll_id, text, position)
		SELECT gen_random_uuid(), p.id, o.text, o.position FROM p, (VALUES ('Elma', 2), ('Portakal', 0), ('Armut', 1)) AS o (text, position)`,
		poll.PG(), c.tayfa.PG())
	fixture(`WITH p AS (INSERT INTO polls (id, tayfa_id, question, created_at, deleted_at) VALUES ($1, $2, 'Silinen', now() - interval '1 hour', now()) RETURNING id)
		INSERT INTO poll_options (id, poll_id, text, position)
		SELECT gen_random_uuid(), p.id, o.text, o.position FROM p, (VALUES ('Portakal', 0), ('Elma', 1)) AS o (text, position)`,
		deleted.PG(), c.tayfa.PG())
	fixture(`INSERT INTO tags (id, tayfa_id, name, name_normalized) VALUES ($1, $2, 'Portakal', 'portakal')`, tag.PG(), c.tayfa.PG())

	at := e.now
	for _, x := range []struct {
		target moderation.Target
		text   string
	}{
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetPoll, ID: poll}, "Portakal"},
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetPoll, ID: deleted}, "Portakal"},
		{moderation.Target{Tayfa: c.tayfa, Kind: moderation.TargetTag, ID: tag}, "Portakal"},
	} {
		at = at.Add(time.Second)
		must(t, moderation.Check(ctx, q, x.target, at, x.text))
	}
	fixture(`DELETE FROM tags WHERE id = $1`, tag.PG())

	flags, err := e.svc.ListModerationFlags(ctx, e.claims)
	must(t, err)
	if len(flags) != 3 {
		t.Fatalf("kuyruk = %+v", flags)
	}
	p, d, g := flags[0], flags[1], flags[2]
	if p.TargetType != moderation.TargetPoll || p.TargetID != poll || p.TayfaID != c.tayfa || p.EventID != (id.ID{}) || p.TargetDeleted ||
		!slices.Equal(p.Texts, []ModerationText{{"option", "Portakal"}, {"option", "Armut"}, {"option", "Elma"}}) ||
		!slices.Equal(p.MatchedTerms, []string{"portakal"}) {
		t.Fatalf("anket = %+v", p)
	}
	if d.TargetType != moderation.TargetPoll || !d.TargetDeleted || len(d.Texts) != 2 {
		t.Fatalf("silinmiş anket = %+v", d)
	}
	if g.TargetType != moderation.TargetTag || g.TargetID != tag || !g.TargetDeleted || len(g.Texts) != 0 {
		t.Fatalf("kalıcı silinmiş etiket = %+v", g)
	}

	must(t, e.svc.DecideModerationFlag(ctx, e.claims, p.ID, FlagCleared, reason))
	must(t, e.svc.DecideModerationFlag(ctx, e.claims, g.ID, FlagCleared, reason))
	a := e.audits(t)
	for _, m := range a[len(a)-2:] {
		if m["action"] != ActionFlagCleared || m["target_type"] != "tayfa" || m["target_id"] != c.tayfa.String() {
			t.Fatalf("karar denetim olayı = %v", m)
		}
	}
}

// TestModerationFlagFields pins what a flag shows the panel: the flagged
// item's text and nothing else of the tayfa (ADR-0047 "Ek: ikinci aşama").
// A new field must be added here on purpose.
func TestModerationFlagFields(t *testing.T) {
	var fields []string
	for _, typ := range []reflect.Type{reflect.TypeFor[ModerationFlag](), reflect.TypeFor[ModerationText]()} {
		for f := range typ.Fields() {
			fields = append(fields, typ.Name()+"."+f.Name)
		}
	}
	want := []string{
		"ModerationFlag.ID", "ModerationFlag.TargetType", "ModerationFlag.TargetID", "ModerationFlag.TayfaID", "ModerationFlag.EventID",
		"ModerationFlag.Categories", "ModerationFlag.CreatedAt", "ModerationFlag.UpdatedAt",
		"ModerationFlag.TayfaName", "ModerationFlag.TayfaDescription", "ModerationFlag.TayfaDeleted", "ModerationFlag.TayfaSuspended",
		"ModerationFlag.EventTitle", "ModerationFlag.EventDescription", "ModerationFlag.EventDeleted",
		"ModerationFlag.Texts", "ModerationFlag.TargetDeleted", "ModerationFlag.OwnerID", "ModerationFlag.MatchedTerms",
		"ModerationText.Field", "ModerationText.Text",
	}
	if !slices.Equal(fields, want) {
		t.Fatalf("işaretin panele gösterdiği alanlar değişti:\n%v", fields)
	}
}
