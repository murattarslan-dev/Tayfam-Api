package jobs

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/signals"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// userAt returns a user ID made at t (UUIDv7 like identity's).
func userAt(t time.Time) id.ID {
	u := signals.AccountFloor(t)
	r := id.New()
	copy(u[9:], r[9:])
	return u
}

// joined writes an active membership of u that started at joined.
func (e *env) joined(t *testing.T, tf, u id.ID, joined time.Time) {
	t.Helper()
	tx, err := e.admin.Begin(ctx)
	must(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SET LOCAL session_replication_role = replica")
	must(t, err)
	must(t, store.New(tx).CreateMembership(ctx, store.CreateMembershipParams{
		TayfaID: tf.PG(), UserID: u.PG(), Role: "member", Status: "active", JoinedVia: "code",
		JoinedAt: pgtype.Timestamptz{Time: joined, Valid: true},
	}))
	must(t, tx.Commit(ctx))
}

func (e *env) reported(t *testing.T, tf, subject id.ID, at time.Time) {
	t.Helper()
	if subject == (id.ID{}) {
		subject = id.New()
	}
	e.exec(t, `INSERT INTO reports (id, tayfa_id, reporter_id, target_type, target_id, subject_user_id, reason, created_at)
		VALUES ($1, $2, $3, 'user', $4, $4, 'spam', $5)`, id.New().PG(), tf.PG(), id.New().PG(), subject.PG(), at)
}

// member writes an active member with an old account who joined long ago.
func (e *env) member(t *testing.T, tf id.ID) id.ID {
	t.Helper()
	u := userAt(e.base.Add(-90 * day))
	e.joined(t, tf, u, e.base.Add(-30*day))
	return u
}

func (e *env) left(t *testing.T, tf, u id.ID, at time.Time) {
	t.Helper()
	e.seedAdmin(t, `INSERT INTO audit_logs (id, tayfa_id, actor_id, action, target_type, target_id, created_at)
		VALUES ($1, $2, $3, 'member.left', 'membership', $3, $4)`, id.New().PG(), tf.PG(), u.PG(), at)
}

func (e *env) blocked(t *testing.T, blocker, blocked id.ID, at time.Time) {
	t.Helper()
	e.seedAdmin(t, `INSERT INTO user_blocks (blocker_id, blocked_id, created_at) VALUES ($1, $2, $3)`, blocker.PG(), blocked.PG(), at)
}

type behaviorFlag struct {
	signals                                                  []string
	reporters, joins, newJoins, departures, blockers, dmDays pgtype.Int4
	status                                                   string
}

// flagsOf returns the target's flags, oldest first.
func (e *env) flagsOf(t *testing.T, target id.ID) []behaviorFlag {
	t.Helper()
	rows, err := e.pool.Query(ctx, `SELECT signals, reporters, joins, new_account_joins, departures, admin_blockers, dm_limit_days, status
		FROM behavior_flags WHERE target_id = $1 ORDER BY created_at, id`, target.PG())
	must(t, err)
	defer rows.Close()
	var out []behaviorFlag
	for rows.Next() {
		var f behaviorFlag
		must(t, rows.Scan(&f.signals, &f.reporters, &f.joins, &f.newJoins, &f.departures, &f.blockers, &f.dmDays, &f.status))
		out = append(out, f)
	}
	must(t, rows.Err())
	return out
}

// TestBehaviorSignals (T-15, ADR-0048; 06-moderasyon §3): each signal flags
// its target once its count reaches the threshold within the window; below
// the threshold, outside the window or before a decision nothing is
// counted.
func TestBehaviorSignals(t *testing.T) {
	e := setup(t)
	now := e.base
	inWindow := now.Add(-time.Hour)
	old := now.Add(-2 * day)

	// Reports: three distinct reporters in a day; three of them about one
	// user. Another tayfa has two in the window and more outside it.
	loud, _ := e.newTayfa(t)
	quiet, _ := e.newTayfa(t)
	reportedUser := id.New()
	for range signals.DefaultReporters {
		e.reported(t, loud, id.ID{}, inWindow)
		e.reported(t, loud, reportedUser, inWindow)
	}
	for range signals.DefaultReporters - 1 {
		e.reported(t, quiet, id.ID{}, inWindow)
	}
	for range 10 {
		e.reported(t, quiet, id.ID{}, old)
	}

	// Growth: ten joined this week, seven with new accounts (70% > 60%);
	// another tayfa has six of ten (not more than 60%); a small one has
	// only new accounts but fewer than ten members.
	fast, _ := e.newTayfa(t)
	settled, _ := e.newTayfa(t)
	small, _ := e.newTayfa(t)
	for i := range 10 {
		fresh, aged := userAt(now.Add(-day)), userAt(now.Add(-60*day))
		if i < 7 {
			e.joined(t, fast, fresh, inWindow)
		} else {
			e.joined(t, fast, aged, inWindow)
		}
		if i < 6 {
			e.joined(t, settled, userAt(now.Add(-day)), inWindow)
		} else {
			e.joined(t, settled, userAt(now.Add(-60*day)), inWindow)
		}
	}
	for range 3 {
		e.joined(t, small, userAt(now.Add(-day)), inWindow)
	}
	// Fewer than five joins in the week do not count, however new
	// (the platform owner's decision of 2026-12-01).
	few, _ := e.newTayfa(t)
	for range 9 {
		e.member(t, few)
	}
	for range signals.DefaultGrowthMinJoins - 1 {
		e.joined(t, few, userAt(now.Add(-day)), inWindow)
	}

	// Departures: 4 of 12 left (33% > 30%); in another tayfa 3 of 13
	// (23%); three members blocked the admin of a third (a stranger's block
	// does not count).
	exodus, _ := e.newTayfa(t)
	calm, _ := e.newTayfa(t)
	blocked, admin := e.newTayfa(t)
	for range 7 {
		e.member(t, exodus)
	}
	for range 4 {
		e.left(t, exodus, id.New(), now.Add(-3*day))
	}
	for range 9 {
		e.member(t, calm)
	}
	for range 3 {
		e.left(t, calm, id.New(), inWindow)
	}
	for i := range 9 {
		m := e.member(t, blocked)
		if i < signals.DefaultAdminBlockers {
			e.blocked(t, m, admin, inWindow)
		}
	}
	e.blocked(t, id.New(), admin, inWindow)

	s := e.at(t, 0)
	run(t, "sinyaller", s.DetectBehaviorSignals, 5)
	if f := e.flagsOf(t, loud); len(f) != 1 || !slices.Equal(f[0].signals, []string{signals.Reports}) || f[0].reporters.Int32 != 6 || f[0].status != "open" {
		t.Fatalf("şikâyet işareti = %+v", f)
	}
	if f := e.flagsOf(t, reportedUser); len(f) != 1 || !slices.Equal(f[0].signals, []string{signals.Reports}) || f[0].reporters.Int32 != 3 {
		t.Fatalf("kişi şikâyet işareti = %+v", f)
	}
	if f := e.flagsOf(t, fast); len(f) != 1 || !slices.Equal(f[0].signals, []string{signals.Growth}) || f[0].joins.Int32 != 10 || f[0].newJoins.Int32 != 7 {
		t.Fatalf("büyüme işareti = %+v", f)
	}
	if f := e.flagsOf(t, exodus); len(f) != 1 || !slices.Equal(f[0].signals, []string{signals.Departures}) || f[0].departures.Int32 != 4 {
		t.Fatalf("ayrılma işareti = %+v", f)
	}
	if f := e.flagsOf(t, blocked); len(f) != 1 || f[0].blockers.Int32 != 3 || f[0].departures.Int32 != 0 {
		t.Fatalf("yönetici engeli işareti = %+v", f)
	}
	for name, tf := range map[string]id.ID{"şikâyet": quiet, "yüzde 60": settled, "küçük": small, "az katılım": few, "ayrılma": calm} {
		if f := e.flagsOf(t, tf); len(f) != 0 {
			t.Errorf("%s: eşik altında işaret: %+v", name, f)
		}
	}

	// A second signal joins the open flag; running again adds no flag.
	for range signals.DefaultReporters {
		e.reported(t, exodus, id.ID{}, inWindow)
	}
	run(t, "ikinci çalışma", s.DetectBehaviorSignals, 6)
	if f := e.flagsOf(t, exodus); len(f) != 1 || !slices.Equal(f[0].signals, []string{signals.Departures, signals.Reports}) || f[0].reporters.Int32 != 3 {
		t.Fatalf("birleşen işaret = %+v", f)
	}
	if n := e.count(t, `SELECT count(*) FROM behavior_flags`); n != 5 {
		t.Fatalf("işaret sayısı %d", n)
	}

	// After "nothing wrong" the same reports are not counted again; new
	// ones after the decision are.
	e.exec(t, `UPDATE behavior_flags SET status = 'cleared', decided_at = $2 WHERE target_id = $1`, loud.PG(), now)
	later := e.at(t, time.Hour)
	run(t, "karardan sonra", later.DetectBehaviorSignals, 5)
	if f := e.flagsOf(t, loud); len(f) != 1 {
		t.Fatalf("kapanan işaret yeniden açıldı: %+v", f)
	}
	for range signals.DefaultReporters {
		e.reported(t, loud, id.ID{}, now.Add(30*time.Minute))
	}
	run(t, "yeni şikâyetler", later.DetectBehaviorSignals, 6)
	if f := e.flagsOf(t, loud); len(f) != 2 || f[1].status != "open" || f[1].reporters.Int32 != 3 {
		t.Fatalf("yeni işaret = %+v", f)
	}

	// Closed flags go a year after the decision.
	run(t, "saklama", e.at(t, signals.FlagRetention+2*day).DetectBehaviorSignals, 1)
	if f := e.flagsOf(t, loud); len(f) != 1 || f[0].status != "open" {
		t.Fatalf("saklama sonrası = %+v", f)
	}
}

// TestRequestSignal: chat's count opens a user flag; a count whose window
// started before the user's last decision, or of a deleted account, does
// nothing.
func TestRequestSignal(t *testing.T) {
	e := setup(t)
	now := e.base
	u := id.New()
	q := store.New(e.pool)
	week := 7 * day
	must(t, signals.ApplyRequests(ctx, q, signals.Requests{User: u, LimitDays: 3, WindowStart: now.Add(-week)}, now))
	must(t, signals.ApplyRequests(ctx, q, signals.Requests{User: u, LimitDays: 4, WindowStart: now.Add(-week)}, now))
	must(t, signals.ApplyRequests(ctx, q, signals.Requests{User: u, LimitDays: 3, WindowStart: now.Add(-week)}, now))
	if f := e.flagsOf(t, u); len(f) != 1 || f[0].dmDays.Int32 != 4 || !slices.Equal(f[0].signals, []string{signals.DMRequests}) {
		t.Fatalf("istek işareti = %+v", f)
	}
	e.exec(t, `UPDATE behavior_flags SET status = 'cleared', decided_at = $2 WHERE target_id = $1`, u.PG(), now)
	must(t, signals.ApplyRequests(ctx, q, signals.Requests{User: u, LimitDays: 4, WindowStart: now.Add(-week)}, now))
	if f := e.flagsOf(t, u); len(f) != 1 {
		t.Fatalf("karardan önceki sayım işaret açtı: %+v", f)
	}
	must(t, signals.ApplyRequests(ctx, q, signals.Requests{User: u, LimitDays: 3, WindowStart: now.Add(time.Minute)}, now.Add(week)))
	if f := e.flagsOf(t, u); len(f) != 2 {
		t.Fatalf("yeni pencere işaret açmadı: %+v", f)
	}

	gone := id.New()
	e.exec(t, `INSERT INTO user_profiles (user_id, source_event_id, deleted_at) VALUES ($1, $2, now())`, gone.PG(), id.New().PG())
	must(t, signals.ApplyRequests(ctx, q, signals.Requests{User: gone, LimitDays: 5, WindowStart: now.Add(-week)}, now))
	if f := e.flagsOf(t, gone); len(f) != 0 {
		t.Fatalf("silinmiş hesaba işaret: %+v", f)
	}
	if err := signals.ApplyRequests(ctx, q, signals.Requests{User: u, LimitDays: 0, WindowStart: now}, now); err == nil {
		t.Fatal("geçersiz sayım kabul edildi")
	}
}

// TestSignalThresholds: a threshold that would flag everything refuses to
// start the jobs.
func TestSignalThresholds(t *testing.T) {
	e := setup(t)
	bad := signals.Defaults()
	bad.Reporters = 1
	if _, err := New(Config{Pool: e.pool, Log: e.log, Signals: bad}); err == nil {
		t.Fatal("eşik 1 kabul edildi")
	}
	bad = signals.Defaults()
	bad.NewAccountPercent = 100
	if _, err := New(Config{Pool: e.pool, Log: e.log, Signals: bad}); err == nil {
		t.Fatal("yüzde 101 kabul edildi")
	}
}
