package admin

import (
	"slices"
	"testing"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// TestBehaviorFlags (T-15, ADR-0048): the queue shows the open flags with
// the tayfa's name and members or the user's name; a decision closes a flag
// once and its audit entry names the tayfa or the user.
func TestBehaviorFlags(t *testing.T) {
	e := setup(t)
	c := e.crew(t)
	user := id.New()
	_, err := e.pool.Exec(ctx, `INSERT INTO user_profiles (user_id, display_name, source_event_id) VALUES ($1, 'Deniz', $2)`, user.PG(), id.New().PG())
	must(t, err)
	_, err = e.pool.Exec(ctx, `INSERT INTO behavior_flags (id, target_type, target_id, tayfa_id, signals, reporters, departures, admin_blockers)
		VALUES ($1, 'tayfa', $2, $2, ARRAY['departures', 'reports'], 4, 0, 3)`, id.New().PG(), c.tayfa.PG())
	must(t, err)
	_, err = e.pool.Exec(ctx, `INSERT INTO behavior_flags (id, target_type, target_id, signals, dm_limit_days, created_at)
		VALUES ($1, 'user', $2, ARRAY['dm_requests'], 3, now() + interval '1 second')`, id.New().PG(), user.PG())
	must(t, err)

	flags, err := e.svc.ListBehaviorFlags(ctx, e.claims)
	must(t, err)
	if len(flags) != 2 {
		t.Fatalf("kuyruk = %+v", flags)
	}
	tf, u := flags[0], flags[1]
	if tf.TargetType != SignalTargetTayfa || tf.TargetID != c.tayfa || !slices.Equal(tf.Signals, []string{"departures", "reports"}) ||
		tf.Reporters != 4 || tf.AdminBlockers != 3 || tf.ActiveMembers != 3 || tf.TayfaName == "" || tf.UserName != "" {
		t.Fatalf("tayfa işareti = %+v", tf)
	}
	if u.TargetType != SignalTargetUser || u.TargetID != user || u.DMLimitDays != 3 || u.UserName != "Deniz" || u.TayfaName != "" {
		t.Fatalf("kişi işareti = %+v", u)
	}

	if f := problemField(e.svc.DecideBehaviorFlag(ctx, e.claims, tf.ID, "maybe", reason)); f != "decision" {
		t.Fatalf("geçersiz karar: %q", f)
	}
	is(t, "gerekçesiz", e.svc.DecideBehaviorFlag(ctx, e.claims, tf.ID, FlagCleared, "kısa"), apperr.ErrReasonRequired)
	must(t, e.svc.DecideBehaviorFlag(ctx, e.claims, tf.ID, FlagCleared, reason))
	must(t, e.svc.DecideBehaviorFlag(ctx, e.claims, u.ID, FlagActioned, reason))
	if f := problemField(e.svc.DecideBehaviorFlag(ctx, e.claims, tf.ID, FlagActioned, reason)); f != "flag_id" {
		t.Fatalf("kapalı işarete ikinci karar: %q", f)
	}
	if f := problemField(e.svc.DecideBehaviorFlag(ctx, e.claims, id.New(), FlagActioned, reason)); f != "flag_id" {
		t.Fatalf("bilinmeyen işaret: %q", f)
	}
	if flags, _ := e.svc.ListBehaviorFlags(ctx, e.claims); len(flags) != 0 {
		t.Fatalf("kapanan işaret kuyrukta: %+v", flags)
	}
	a := e.audits(t)
	if len(a) != 2 {
		t.Fatalf("denetim olayları = %v", a)
	}
	if a[0]["action"] != ActionSignalCleared || a[0]["target_type"] != "tayfa" || a[0]["target_id"] != c.tayfa.String() || a[0]["tayfa_id"] != c.tayfa.String() {
		t.Fatalf("tayfa kararı = %v", a[0])
	}
	if a[1]["action"] != ActionSignalActioned || a[1]["target_type"] != "user" || a[1]["target_id"] != user.String() || a[1]["tayfa_id"] != "" {
		t.Fatalf("kişi kararı = %v", a[1])
	}
}
