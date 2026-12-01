package discover

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"google.golang.org/protobuf/proto"

	coredb "github.com/murattarslan-dev/tayfam-api/db/core"
	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/access"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/membership"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/report"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/social"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/stats"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/tayfa"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/db/dbtest"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/ratelimit"
)

var ctx = context.Background()

type env struct {
	pool  *pgxpool.Pool
	admin *pgxpool.Pool
	base  time.Time
}

func setup(t *testing.T) *env {
	t.Helper()
	d := dbtest.Open(t, "core", coredb.Migrations())
	return &env{pool: d.App, admin: d.Admin, base: time.Now().UTC().Truncate(time.Microsecond)}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// svc has DISCOVER_ENABLED = enabled and SAFETY_CONTACT_ENABLED on (its
// default).
func (e *env) svc(t *testing.T, enabled bool, d time.Duration) *Service {
	t.Helper()
	return e.svcFlags(t, enabled, true, d)
}

func (e *env) svcFlags(t *testing.T, discover, safety bool, d time.Duration) *Service {
	t.Helper()
	now := e.base.Add(d)
	s, err := New(Config{Pool: e.pool, Enabled: discover, SafetyContactEnabled: safety, Now: func() time.Time { return now }})
	must(t, err)
	return s
}

func (e *env) members(t *testing.T, enabled bool) *membership.Service {
	t.Helper()
	now := e.base
	s, err := membership.New(membership.Config{
		Pool: e.pool, JoinLimiter: ratelimit.NewPer(100, time.Hour), DiscoverEnabled: enabled,
		Now: func() time.Time { return now },
	})
	must(t, err)
	return s
}

// exec runs sql as the superuser with triggers off (seeding).
func (e *env) seedExec(t *testing.T, sql string, args ...any) {
	t.Helper()
	tx, err := e.admin.Begin(ctx)
	must(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SET LOCAL session_replication_role = replica")
	must(t, err)
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	must(t, tx.Commit(ctx))
}

// exec runs sql as the superuser with triggers on.
// execAs runs sql with every trigger, as actor (app.actor_id).
func (e *env) execAs(t *testing.T, actor id.ID, sql string, args ...any) {
	t.Helper()
	tx, err := e.admin.Begin(ctx)
	must(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SELECT set_config('app.actor_id', $1, true)", actor.String())
	must(t, err)
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	must(t, tx.Commit(ctx))
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.admin.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) one(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var s pgtype.Text
	if err := e.admin.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return s.String
}

// user writes a live profile copy.
func (e *env) user(t *testing.T, name, visibility string) id.ID {
	t.Helper()
	u := id.New()
	e.seedExec(t, `INSERT INTO user_profiles (user_id, display_name, source_event_id, activity_visibility) VALUES ($1, $2, $3, $4)`,
		u.PG(), name, id.New().PG(), visibility)
	return u
}

func (e *env) friends(t *testing.T, a, b id.ID) {
	t.Helper()
	lo, hi := a, b
	if strings.Compare(hi.String(), lo.String()) < 0 {
		lo, hi = hi, lo
	}
	e.seedExec(t, `INSERT INTO friendships (user_low_id, user_high_id, status, requested_by, accepted_at) VALUES ($1, $2, 'accepted', $1, now())`,
		lo.PG(), hi.PG())
}

func (e *env) member(t *testing.T, tf, u id.ID, role, status, via string) {
	t.Helper()
	var joined any
	if status == "active" {
		joined = e.base
	}
	if via == "discover" && status == "active" {
		// Through the real triggers, so discover_joins gets its mark.
		e.seedExec(t, `INSERT INTO memberships (tayfa_id, user_id, role, status, joined_via) VALUES ($1, $2, 'member', 'pending', 'discover')`,
			tf.PG(), u.PG())
		// Approved by one of the tayfa's admins.
		var approver pgtype.UUID
		must(t, e.admin.QueryRow(ctx, `SELECT user_id FROM memberships WHERE tayfa_id = $1 AND status = 'active'
		    AND role IN ('owner', 'admin') ORDER BY joined_at LIMIT 1`, tf.PG()).Scan(&approver))
		e.execAs(t, id.ID(approver.Bytes), `UPDATE memberships SET status = 'active', joined_at = $3, approved_by = $4
		    WHERE tayfa_id = $1 AND user_id = $2`, tf.PG(), u.PG(), e.base, approver)
		if role != "member" {
			e.seedExec(t, `UPDATE memberships SET role = $3 WHERE tayfa_id = $1 AND user_id = $2`, tf.PG(), u.PG(), role)
		}
		return
	}
	e.seedExec(t, `INSERT INTO memberships (tayfa_id, user_id, role, status, joined_via, joined_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		tf.PG(), u.PG(), role, status, via, joined)
}

// listedTayfa creates a tayfa through the tayfa service with admin as its
// creator, adds extra active members up to n, and makes it listable
// (listed + approved).
func (e *env) listedTayfa(t *testing.T, n int) (tf, admin id.ID) {
	t.Helper()
	admin = e.user(t, "Yönetici", "tayfa")
	ts, err := tayfa.New(tayfa.Config{Pool: e.pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	must(t, err)
	v, err := ts.Create(ctx, admin, tayfa.CreateInput{Name: "Yürüyüşçüler " + id.New().String()[:8], ClientRequestID: id.New().String()})
	must(t, err)
	tf = v.ID
	for range n - 1 {
		e.member(t, tf, e.user(t, "Üye", "tayfa"), "member", "active", "code")
	}
	e.seedExec(t, `UPDATE tayfas SET visibility = 'listed' WHERE id = $1`, tf.PG())
	e.seedExec(t, `INSERT INTO tayfa_discover (tayfa_id, status, requested_at, requested_by, reviewed_at, status_changed_at)
	    VALUES ($1, 'approved', now(), $2, now(), now())`, tf.PG(), admin.PG())
	return tf, admin
}

type eventOpts struct {
	discoverable bool
	mode         string
	start, end   time.Duration
	status       string
}

func defaultEvent() eventOpts {
	return eventOpts{discoverable: true, mode: "in_person", start: 48 * time.Hour, end: 50 * time.Hour, status: "scheduled"}
}

func (e *env) event(t *testing.T, tf, organizer id.ID, o eventOpts) id.ID {
	t.Helper()
	ev := id.New()
	if o.mode == "online" {
		e.seedExec(t, `INSERT INTO events (id, tayfa_id, type, mode, title, starts_at, ends_at, online_url, discoverable, status, created_by)
		    VALUES ($1, $2, 'general', 'online', 'Çevrim içi', $3, $4, 'https://example.com/x', $5, $6, $7)`,
			ev.PG(), tf.PG(), e.base.Add(o.start), e.base.Add(o.end), o.discoverable, o.status, organizer.PG())
	} else {
		e.seedExec(t, `INSERT INTO events (id, tayfa_id, type, mode, title, description, starts_at, ends_at, meeting_point_name, meeting_lat, meeting_lng, city, district, discoverable, status, cancelled_at, cancel_reason, created_by)
		    VALUES ($1, $2, 'hike', 'in_person', 'Belgrad yürüyüşü', 'Gizli adres: X sokak', $3, $4, 'Bahçeköy girişi', 41.17, 28.98, 'İstanbul', 'Sarıyer', $5, $6,
		            CASE WHEN $6 = 'cancelled' THEN now() END, CASE WHEN $6 = 'cancelled' THEN 'iptal' END, $7)`,
			ev.PG(), tf.PG(), e.base.Add(o.start), e.base.Add(o.end), o.discoverable, o.status, organizer.PG())
	}
	return ev
}

func (e *env) rsvp(t *testing.T, ev, u id.ID, status, attendance string) {
	t.Helper()
	var method any
	if attendance == "attended" {
		method = "organizer"
	}
	e.seedExec(t, `INSERT INTO event_rsvps (event_id, user_id, status, attendance, attendance_method) VALUES ($1, $2, $3, $4, $5)`,
		ev.PG(), u.PG(), status, attendance, method)
}

// scenario is the base case of the listing table: viewer's friend Ayşe is
// an active member of a listable five-member tayfa and going to its
// discoverable in-person event in two days.
type scenario struct {
	viewer, friend, tf, admin, ev id.ID
}

func (e *env) scenario(t *testing.T) scenario {
	t.Helper()
	tf, admin := e.listedTayfa(t, 4)
	friend := e.user(t, "Ayşe", "tayfa")
	e.member(t, tf, friend, "member", "active", "code")
	viewer := e.user(t, "İzleyici", "tayfa")
	e.friends(t, viewer, friend)
	ev := e.event(t, tf, admin, defaultEvent())
	e.rsvp(t, ev, friend, "going", "unknown")
	return scenario{viewer: viewer, friend: friend, tf: tf, admin: admin, ev: ev}
}

func (e *env) feed(t *testing.T, viewer id.ID) []Item {
	t.Helper()
	items, err := e.svc(t, true, 0).Feed(ctx, viewer)
	must(t, err)
	return items
}

// TestFeatureDisabled: with DISCOVER_ENABLED off nothing is listed and the
// Keşfet methods fail before reading anything; the tayfa setting works.
// SAFETY_CONTACT_ENABLED is separate.
func TestFeatureDisabled(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("bayrak açıkken akış: %d", len(items))
	}
	off := e.svc(t, false, 0)
	items, err := off.Feed(ctx, sc.viewer)
	if !errors.Is(err, apperr.ErrFeatureDisabled) || items != nil {
		t.Fatalf("kapalı akış: %v %v", items, err)
	}
	if _, err := e.members(t, false).JoinFromDiscover(ctx, sc.viewer, sc.tf); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("kapalı katılım: %v", err)
	}
	if _, err := off.SetFeedback(ctx, sc.friend, sc.tf, sc.ev, AnswerOK); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("kapalı geri bildirim: %v", err)
	}
	// The safety contact has its own flag (on by default) and works on
	// every in-person event while Keşfet is off.
	if _, err := off.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, sc.viewer, 0); err != nil {
		t.Fatalf("Keşfet kapalıyken güvenlik kişisi: %v", err)
	}
	if got, err := off.ListSafetyShares(ctx, sc.viewer); err != nil || len(got) != 1 {
		t.Fatalf("Keşfet kapalıyken paylaşımlar: %+v %v", got, err)
	}
	noSafety := e.svcFlags(t, true, false, 0)
	if _, err := noSafety.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, sc.viewer, 0); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("kapalı güvenlik kişisi: %v", err)
	}
	// The caller's own existing row is still read (issue #221); without
	// one reading is gated.
	if got, err := noSafety.GetSafetyContact(ctx, sc.friend, sc.tf, sc.ev); err != nil || got.Contact.ID != sc.viewer {
		t.Fatalf("bayrak kapalıyken kendi kaydını okuma: %+v %v", got, err)
	}
	if _, err := noSafety.GetSafetyContact(ctx, sc.admin, sc.tf, sc.ev); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("kapalı güvenlik kişisi okuma: %v", err)
	}
	if _, err := noSafety.ListSafetyShares(ctx, sc.viewer); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("kapalı paylaşımlar: %v", err)
	}
	// A safety net that was set can still be closed.
	if _, err := noSafety.MarkReturned(ctx, sc.friend, sc.tf, sc.ev); err != nil {
		t.Fatalf("bayrak kapalıyken döndüm: %v", err)
	}
	must(t, noSafety.ClearSafetyContact(ctx, sc.friend, sc.tf, sc.ev))
	// The admins' setting does not depend on the flag.
	if st, err := off.GetTayfa(ctx, sc.admin, sc.tf); err != nil || st.State != StateListed {
		t.Fatalf("kapalıyken ayar: %+v %v", st, err)
	}
}

// TestFeedListing is the listing table: the base case is listed with its
// one visible friend; every rule of the tayfa and the event takes it out
// (ADR-0033 §3); the friend rules only change who is shown (ADR-0035:
// Keşfet is open to everyone, a hidden friend is neither shown nor
// counted). A block between the viewer and any active member hides the
// tayfa (ADR-0035 §3). Subtests share one database, so every viewer sees
// every other subtest's listable events too: the check looks for the
// scenario's own event.
func TestFeedListing(t *testing.T) {
	e := setup(t)
	for name, tc := range map[string]struct {
		change  func(t *testing.T, sc scenario)
		listed  bool
		friends int32 // visible friends when listed
	}{
		"temel durum": {func(*testing.T, scenario) {}, true, 1},
		"5 üyenin altı": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `DELETE FROM memberships WHERE tayfa_id = $1 AND role = 'member' AND user_id <> $2 AND user_id IN
			    (SELECT user_id FROM memberships WHERE tayfa_id = $1 AND role = 'member' AND user_id <> $2 LIMIT 1)`, sc.tf.PG(), sc.friend.PG())
		}, false, 0},
		"panel onayı bekliyor": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfa_discover SET status = 'pending' WHERE tayfa_id = $1`, sc.tf.PG())
		}, false, 0},
		"başvuru yok": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `DELETE FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG())
		}, false, 0},
		"reddedildi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfa_discover SET status = 'rejected' WHERE tayfa_id = $1`, sc.tf.PG())
		}, false, 0},
		"düşürüldü": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfa_discover SET status = 'dropped', drop_reason = 'member_report' WHERE tayfa_id = $1`, sc.tf.PG())
		}, false, 0},
		"arkadaş Keşfet'te görünmek istemiyor": {func(t *testing.T, sc scenario) {
			off := false
			s, err := social.New(social.Config{Pool: e.pool})
			must(t, err)
			_, err = s.UpdateSocialSettings(ctx, sc.friend, social.SettingsUpdate{DiscoverVisibleToFriends: &off})
			must(t, err)
		}, true, 0},
		"arkadaş Keşfet ayarını açık bıraktı": {func(t *testing.T, sc scenario) {
			on := true
			s, err := social.New(social.Config{Pool: e.pool})
			must(t, err)
			st, err := s.UpdateSocialSettings(ctx, sc.friend, social.SettingsUpdate{DiscoverVisibleToFriends: &on})
			must(t, err)
			if !st.DiscoverVisibleToFriends || !st.ProfilingEnabled {
				t.Fatalf("ayarlar: %+v", st)
			}
		}, true, 1},
		"etkinlik modülü kapalı": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfa_modules SET enabled = false WHERE tayfa_id = $1 AND module = 'events'`, sc.tf.PG())
		}, false, 0},
		"yönetici kapattı (gizli tayfa)": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfas SET visibility = 'private' WHERE id = $1`, sc.tf.PG())
		}, false, 0},
		"askıda": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfas SET suspended_at = now(), suspended_reason = 'inceleme', suspended_by = $2 WHERE id = $1`, sc.tf.PG(), id.New().PG())
		}, false, 0},
		"arşivlendi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE tayfas SET status = 'archived', warned_at = now(), archived_at = now() WHERE id = $1`, sc.tf.PG())
		}, false, 0},
		"etkinlik işaretsiz (özel adres)": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE events SET discoverable = false WHERE id = $1`, sc.ev.PG())
		}, false, 0},
		"etkinlik iptal": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE events SET status = 'cancelled', cancelled_at = now(), cancel_reason = 'x', cancelled_by = $2 WHERE id = $1`, sc.ev.PG(), sc.admin.PG())
		}, false, 0},
		"etkinlik silindi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE events SET deleted_at = now(), deleted_by = $2 WHERE id = $1`, sc.ev.PG(), sc.admin.PG())
		}, false, 0},
		"etkinlik bitti": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE events SET starts_at = $2, ends_at = $3 WHERE id = $1`, sc.ev.PG(), e.base.Add(-3*time.Hour), e.base.Add(-time.Hour))
		}, false, 0},
		"30 günden sonra": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE events SET starts_at = $2, ends_at = $3 WHERE id = $1`, sc.ev.PG(), e.base.Add(31*24*time.Hour), e.base.Add(31*24*time.Hour+time.Hour))
		}, false, 0},
		"süren etkinlikte katıldı": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE events SET starts_at = $2, ends_at = $3 WHERE id = $1`, sc.ev.PG(), e.base.Add(-time.Hour), e.base.Add(time.Hour))
			e.seedExec(t, `UPDATE event_rsvps SET status = 'maybe', attendance = 'attended', attendance_method = 'organizer' WHERE event_id = $1`, sc.ev.PG())
		}, true, 1},
		"arkadaş belki dedi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE event_rsvps SET status = 'maybe' WHERE event_id = $1`, sc.ev.PG())
		}, true, 0},
		"arkadaşın geçmişi gizli": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE user_profiles SET activity_visibility = 'private' WHERE user_id = $1`, sc.friend.PG())
		}, true, 0},
		"arkadaşın geçmişi herkese açık": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE user_profiles SET activity_visibility = 'public' WHERE user_id = $1`, sc.friend.PG())
		}, true, 1},
		"arkadaşlık isteği bekliyor": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `UPDATE friendships SET status = 'pending', accepted_at = NULL`)
		}, true, 0},
		"arkadaş engelledi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.friend.PG(), sc.viewer.PG())
		}, false, 0},
		"arkadaş platformda banlı": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `INSERT INTO user_platform_bans (user_id, banned_at, event_id) VALUES ($1, now(), $2)`, sc.friend.PG(), id.New().PG())
		}, true, 0},
		"arkadaş tayfadan ayrıldı": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `DELETE FROM memberships WHERE tayfa_id = $1 AND user_id = $2`, sc.tf.PG(), sc.friend.PG())
			e.member(t, sc.tf, e.user(t, "Yeni", "tayfa"), "member", "active", "code")
		}, true, 0},
		"arkadaşlık yok": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `DELETE FROM friendships WHERE $1 IN (user_low_id, user_high_id)`, sc.viewer.PG())
		}, true, 0},
		"izleyici arkadaşı engelledi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.viewer.PG(), sc.friend.PG())
		}, false, 0},
		"izleyici bir üyeyi engelledi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.viewer.PG(), sc.admin.PG())
		}, false, 0},
		"bir üye izleyiciyi engelledi": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.admin.PG(), sc.viewer.PG())
		}, false, 0},
		"tayfa dışından biriyle engel": {func(t *testing.T, sc scenario) {
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.viewer.PG(), e.user(t, "Yabancı", "tayfa").PG())
		}, true, 1},
		"engellenen tayfadan ayrıldı": {func(t *testing.T, sc scenario) {
			other := e.user(t, "Eski üye", "tayfa")
			e.member(t, sc.tf, other, "member", "active", "code")
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, other.PG(), sc.viewer.PG())
			e.seedExec(t, `DELETE FROM memberships WHERE tayfa_id = $1 AND user_id = $2`, sc.tf.PG(), other.PG())
		}, true, 1},
		"engellenenin isteği bekliyor": {func(t *testing.T, sc scenario) {
			other := e.user(t, "Bekleyen", "tayfa")
			e.member(t, sc.tf, other, "member", "pending", "code")
			e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.viewer.PG(), other.PG())
		}, true, 1},
		"izleyici zaten üye": {func(t *testing.T, sc scenario) {
			e.member(t, sc.tf, sc.viewer, "member", "active", "code")
		}, false, 0},
		"izleyicinin isteği bekliyor": {func(t *testing.T, sc scenario) {
			e.member(t, sc.tf, sc.viewer, "member", "pending", "code")
		}, false, 0},
		"izleyici tayfada banlı": {func(t *testing.T, sc scenario) {
			e.member(t, sc.tf, sc.viewer, "member", "banned", "code")
		}, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			sc := e.scenario(t)
			tc.change(t, sc)
			var it *Item
			for _, x := range e.feed(t, sc.viewer) {
				if x.EventID == sc.ev {
					it = &x
				}
			}
			if got := it != nil; got != tc.listed {
				t.Fatalf("listelendi mi = %v, beklenen %v", got, tc.listed)
			}
			if it != nil && (it.FriendCount != tc.friends || int32(len(it.Friends)) != tc.friends) {
				t.Fatalf("görünür arkadaş = %d %v, beklenen %d", it.FriendCount, it.Friends, tc.friends)
			}
			ok, err := store.New(e.pool).DiscoverTayfaVisible(ctx, store.DiscoverTayfaVisibleParams{
				Viewer: sc.viewer.PG(), Now: pgtype.Timestamptz{Time: e.base, Valid: true},
				Until: pgtype.Timestamptz{Time: e.base.Add(access.DiscoverFeedAhead), Valid: true}, TayfaID: sc.tf.PG(),
			})
			must(t, err)
			if ok != tc.listed {
				t.Fatalf("katılım kuralı akışla aynı değil: %v", ok)
			}
		})
	}
}

// TestInstantTayfaNeverListed (ADR-0033 §12, ADR-0032): an instant tayfa
// is never listed, even with an approved application and listed
// visibility forced around its CHECK; its admin cannot apply; a private
// tayfa is never listed either.
func TestInstantTayfaNeverListed(t *testing.T) {
	e := setup(t)
	listable := func(tf id.ID) bool {
		var ok bool
		must(t, e.admin.QueryRow(ctx, `SELECT tayfa_discover_listable($1)`, tf.PG()).Scan(&ok))
		return ok
	}

	// Private (the admins turned Keşfet off).
	sc := e.scenario(t)
	e.seedExec(t, `UPDATE tayfas SET visibility = 'private' WHERE id = $1`, sc.tf.PG())
	if items := e.feed(t, sc.viewer); len(items) != 0 || listable(sc.tf) {
		t.Fatalf("gizli tayfa listelendi: %d", len(items))
	}

	// Instant: the kind alone keeps it out. The test database is this
	// test's own, so the CHECK that keeps instant tayfas private is dropped
	// to stand for a row that slipped past it.
	sc = e.scenario(t)
	e.seedExec(t, `ALTER TABLE tayfas DROP CONSTRAINT tayfas_instant_private`)
	e.seedExec(t, `UPDATE tayfas SET kind = 'instant' WHERE id = $1`, sc.tf.PG())
	if items := e.feed(t, sc.viewer); len(items) != 0 || listable(sc.tf) {
		t.Fatalf("anlık tayfa listelendi: %d", len(items))
	}
	e.seedExec(t, `UPDATE tayfas SET kind = 'standard' WHERE id = $1`, sc.tf.PG())
	if !listable(sc.tf) {
		t.Fatal("aynı tayfa standart iken listelenmeli")
	}
	e.seedExec(t, `ALTER TABLE tayfas ADD CONSTRAINT tayfas_instant_private CHECK (kind <> 'instant' OR (visibility = 'private' AND join_policy = 'approval'))`)

	// The CHECK of 00027: an instant tayfa cannot be made listed.
	if _, err := e.admin.Exec(ctx, `UPDATE tayfas SET kind = 'instant', visibility = 'listed' WHERE id = $1`, sc.tf.PG()); err == nil {
		t.Fatal("anlık tayfa listed yapılabildi")
	}
}

// TestInstantTayfaCannotApply: the admin of an instant tayfa gets
// tayfa-not-found from the Keşfet setting.
func TestInstantTayfaCannotApply(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	e.seedExec(t, `UPDATE tayfas SET kind = 'instant', visibility = 'private', join_policy = 'approval' WHERE id = $1`, sc.tf.PG())
	s := e.svc(t, true, 0)
	if _, err := s.SetTayfa(ctx, sc.admin, sc.tf, true); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("anlık tayfa başvurdu: %v", err)
	}
	if _, err := s.GetTayfa(ctx, sc.admin, sc.tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("anlık tayfa durumu: %v", err)
	}
}

// TestFeedItem: facts, visible friends only, no location, no score.
func TestFeedItem(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	// A second visible friend and a hidden one at the same event.
	can := e.user(t, "Can", "public")
	e.member(t, sc.tf, can, "member", "active", "code")
	e.friends(t, sc.viewer, can)
	e.rsvp(t, sc.ev, can, "going", "unknown")
	hidden := e.user(t, "Gizli", "private")
	e.member(t, sc.tf, hidden, "member", "active", "code")
	e.friends(t, sc.viewer, hidden)
	e.rsvp(t, sc.ev, hidden, "going", "unknown")
	// Facts: one frozen event with two verified attendances; a recent one
	// does not count yet.
	old := e.event(t, sc.tf, sc.admin, eventOpts{discoverable: false, mode: "in_person", start: -10 * 24 * time.Hour, end: -10*24*time.Hour + time.Hour, status: "scheduled"})
	e.rsvp(t, old, sc.friend, "going", "attended")
	e.rsvp(t, old, can, "going", "attended")
	recent := e.event(t, sc.tf, sc.admin, eventOpts{discoverable: false, mode: "in_person", start: -2 * 24 * time.Hour, end: -2*24*time.Hour + time.Hour, status: "scheduled"})
	e.rsvp(t, recent, sc.friend, "going", "attended")

	items := e.feed(t, sc.viewer)
	if len(items) != 1 {
		t.Fatalf("öğe: %d", len(items))
	}
	it := items[0]
	if it.FriendCount != 2 || len(it.Friends) != 2 || it.EventCount != 1 || it.AttendanceCount != 2 {
		t.Fatalf("öğe: %+v", it)
	}
	for _, f := range it.Friends {
		if f.ID == hidden {
			t.Fatal("geçmişi gizli arkadaş gösterildi")
		}
	}
	if it.City != "İstanbul" || it.District != "Sarıyer" || it.EventID != sc.ev || it.TayfaID != sc.tf {
		t.Fatalf("öğe alanları: %+v", it)
	}
	// The item type has no place for a score, coordinates, a meeting point
	// or the description.
	typ := reflect.TypeOf(Item{})
	for i := range typ.NumField() {
		n := strings.ToLower(typ.Field(i).Name)
		for _, banned := range []string{"score", "rank", "lat", "lng", "meeting", "description"} {
			if strings.Contains(n, banned) && n != "tayfadescription" {
				t.Errorf("Item alanı %s", typ.Field(i).Name)
			}
		}
	}
}

// TestFeedRanking: the friendship score orders the feed while both sides
// profile; with the viewer's profiling off, the number of friends decides;
// events with no visible friend follow by start and ID (ADR-0035).
func TestFeedRanking(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t) // event 1: Ayşe, in two days
	// Event 2 in another tayfa, three days ahead, with Bora and Cem.
	tf2, admin2 := e.listedTayfa(t, 3)
	bora, cem := e.user(t, "Bora", "tayfa"), e.user(t, "Cem", "tayfa")
	for _, u := range []id.ID{bora, cem} {
		e.member(t, tf2, u, "member", "active", "code")
		e.friends(t, sc.viewer, u)
	}
	o := defaultEvent()
	o.start, o.end = 72*time.Hour, 74*time.Hour
	ev2 := e.event(t, tf2, admin2, o)
	e.rsvp(t, ev2, bora, "going", "unknown")
	e.rsvp(t, ev2, cem, "going", "unknown")

	order := func() []id.ID {
		var out []id.ID
		for _, it := range e.feed(t, sc.viewer) {
			out = append(out, it.EventID)
		}
		return out
	}
	// No scores: more friends first.
	if got := order(); len(got) != 2 || got[0] != ev2 {
		t.Fatalf("puansız sıra: %v", got)
	}
	// A strong score with Ayşe puts event 1 first.
	score := func(a, b id.ID, s float64) {
		lo, hi := a, b
		if strings.Compare(hi.String(), lo.String()) < 0 {
			lo, hi = hi, lo
		}
		e.seedExec(t, `INSERT INTO friend_scores (user_low_id, user_high_id, score, shared_count, last_shared_at, computed_at) VALUES ($1, $2, $3, 5, now(), now())`,
			lo.PG(), hi.PG(), s)
	}
	score(sc.viewer, sc.friend, 9)
	if got := order(); got[0] != sc.ev {
		t.Fatalf("puanlı sıra: %v", got)
	}
	// The viewer turns profiling off: the score is not used.
	e.seedExec(t, `INSERT INTO social_settings (user_id, profiling_enabled) VALUES ($1, false)`, sc.viewer.PG())
	if got := order(); got[0] != ev2 {
		t.Fatalf("izleyicinin profillemesi kapalı: %v", got)
	}
	// The friend's profiling off has the same effect.
	e.seedExec(t, `DELETE FROM social_settings WHERE user_id = $1`, sc.viewer.PG())
	e.seedExec(t, `INSERT INTO social_settings (user_id, profiling_enabled) VALUES ($1, false)`, sc.friend.PG())
	if got := order(); got[0] != ev2 {
		t.Fatalf("arkadaşın profillemesi kapalı: %v", got)
	}

	// Keşfet is open to everyone (ADR-0035): events with no visible friend
	// are listed too, after those with friends, by start and then ID, even
	// when they start sooner.
	tf3, admin3 := e.listedTayfa(t, 5)
	o.start, o.end = 12*time.Hour, 14*time.Hour
	soon := e.event(t, tf3, admin3, o)
	o.start, o.end = 24*time.Hour, 26*time.Hour
	tieA, tieB := e.event(t, tf3, admin3, o), e.event(t, tf3, admin3, o)
	if strings.Compare(tieB.String(), tieA.String()) < 0 {
		tieA, tieB = tieB, tieA
	}
	got := order()
	want := []id.ID{ev2, sc.ev, soon, tieA, tieB}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("arkadaşsız öğelerle sıra: %v, beklenen %v", got, want)
	}
	for _, it := range e.feed(t, sc.viewer) {
		if it.TayfaID == tf3 && (it.FriendCount != 0 || len(it.Friends) != 0) {
			t.Fatalf("arkadaşsız öğe: %+v", it)
		}
	}
	// A viewer with no friends at all sees the same events, by start.
	lonely := e.user(t, "Yalnız", "tayfa")
	var lonelyOrder []id.ID
	for _, it := range e.feed(t, lonely) {
		lonelyOrder = append(lonelyOrder, it.EventID)
	}
	if want := []id.ID{soon, tieA, tieB, sc.ev, ev2}; !reflect.DeepEqual(lonelyOrder, want) {
		t.Fatalf("arkadaşı olmayan izleyicinin sırası: %v, beklenen %v", lonelyOrder, want)
	}
}

// TestTayfaSetting: admins turn Keşfet on (five members, into the queue)
// and off; the state never says why a tayfa was taken out.
func TestTayfaSetting(t *testing.T) {
	e := setup(t)
	s := e.svc(t, false, 0)
	admin := e.user(t, "Yönetici", "tayfa")
	ts, err := tayfa.New(tayfa.Config{Pool: e.pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	must(t, err)
	v, err := ts.Create(ctx, admin, tayfa.CreateInput{Name: "Kitap Kulübü", ClientRequestID: id.New().String()})
	must(t, err)
	tf := v.ID
	plain := e.user(t, "Üye", "tayfa")
	e.member(t, tf, plain, "member", "active", "code")

	if st, err := s.GetTayfa(ctx, admin, tf); err != nil || st != (TayfaState{State: StateOff, StatsShowcase: true}) {
		t.Fatalf("başlangıç: %+v %v", st, err)
	}
	if _, err := s.SetTayfa(ctx, plain, tf, true); !errors.Is(err, apperr.ErrPermissionDenied) {
		t.Fatalf("üye açtı: %v", err)
	}
	if _, err := s.GetTayfa(ctx, e.user(t, "Yabancı", "tayfa"), tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("yabancı okudu: %v", err)
	}
	if _, err := s.SetTayfa(ctx, admin, tf, true); !errors.Is(err, apperr.ErrDiscoverTooFewMembers) {
		t.Fatalf("2 üyeyle açıldı: %v", err)
	}
	for range 3 {
		e.member(t, tf, e.user(t, "Üye", "tayfa"), "member", "active", "code")
	}
	st, err := s.SetTayfa(ctx, admin, tf, true)
	if err != nil || st != (TayfaState{State: StatePending, Enabled: true, StatsShowcase: true}) {
		t.Fatalf("açma: %+v %v", st, err)
	}
	if n := e.one(t, `SELECT count(*)::text FROM audit_logs WHERE tayfa_id = $1 AND action = 'tayfa.discover_enabled'`, tf.PG()); n != "1" {
		t.Fatalf("denetim kaydı: %s", n)
	}
	e.exec(t, `UPDATE tayfa_discover SET status = 'approved', reviewed_at = now() WHERE tayfa_id = $1`, tf.PG())
	if st, _ := s.GetTayfa(ctx, admin, tf); st.State != StateListed {
		t.Fatalf("onaylı: %+v", st)
	}
	// Turning it off and on keeps the approval.
	if st, _ := s.SetTayfa(ctx, admin, tf, false); st != (TayfaState{State: StateOff, StatsShowcase: true}) {
		t.Fatalf("kapatma: %+v", st)
	}
	if st, _ := s.SetTayfa(ctx, admin, tf, true); st.State != StateListed {
		t.Fatalf("yeniden açma: %+v", st)
	}
	// Dropped: under review, and turning it off and on does not escape it.
	e.exec(t, `UPDATE tayfa_discover SET status = 'dropped', drop_reason = 'member_report' WHERE tayfa_id = $1`, tf.PG())
	_, _ = s.SetTayfa(ctx, admin, tf, false)
	if st, _ := s.SetTayfa(ctx, admin, tf, true); st.State != StateUnderReview {
		t.Fatalf("düşürülmüş: %+v", st)
	}
	// Rejected: turning it on asks again.
	e.exec(t, `UPDATE tayfa_discover SET status = 'rejected', drop_reason = NULL, reviewed_at = now() WHERE tayfa_id = $1`, tf.PG())
	if st, _ := s.GetTayfa(ctx, admin, tf); st.State != StateRejected {
		t.Fatalf("ret: %+v", st)
	}
	_, _ = s.SetTayfa(ctx, admin, tf, false)
	if st, _ := s.SetTayfa(ctx, admin, tf, true); st.State != StatePending {
		t.Fatalf("retten sonra yeniden başvuru: %+v", st)
	}
}

// TestStatsShowcaseSetting (issue #267, ADR-0026 §3): on by default; only
// an admin changes it, also while the tayfa is not in Keşfet and with the
// flag off; a change is audited, the same value records nothing.
func TestStatsShowcaseSetting(t *testing.T) {
	e := setup(t)
	s := e.svc(t, false, 0)
	tf, admin := e.listedTayfa(t, 5)
	mod := e.user(t, "Moderatör", "tayfa")
	e.member(t, tf, mod, "moderator", "active", "code")
	plain := e.user(t, "Üye", "tayfa")
	e.member(t, tf, plain, "member", "active", "code")

	if st, err := s.GetTayfa(ctx, admin, tf); err != nil || !st.StatsShowcase {
		t.Fatalf("varsayılan: %+v %v", st, err)
	}
	for _, u := range []id.ID{mod, plain} {
		if _, err := s.SetStatsShowcase(ctx, u, tf, false); !errors.Is(err, apperr.ErrPermissionDenied) {
			t.Fatalf("yönetici olmayan değiştirdi: %v", err)
		}
	}
	if _, err := s.SetStatsShowcase(ctx, e.user(t, "Yabancı", "tayfa"), tf, false); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("yabancı değiştirdi: %v", err)
	}
	st, err := s.SetStatsShowcase(ctx, admin, tf, false)
	if err != nil || st != (TayfaState{State: StateListed, Enabled: true}) {
		t.Fatalf("gizleme: %+v %v", st, err)
	}
	if _, err := s.SetStatsShowcase(ctx, admin, tf, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.SetStatsShowcase(ctx, admin, tf, true); !st.StatsShowcase {
		t.Fatalf("gösterme: %+v", st)
	}
	for action, want := range map[string]string{AuditStatsShowcaseHidden: "1", AuditStatsShowcaseShown: "1"} {
		if n := e.one(t, `SELECT count(*)::text FROM audit_logs WHERE tayfa_id = $1 AND action = $2`, tf.PG(), action); n != want {
			t.Fatalf("denetim kaydı %s: %s", action, n)
		}
	}
	if v := e.one(t, `SELECT stats_showcase::text FROM tayfas WHERE id = $1`, tf.PG()); v != "true" {
		t.Fatalf("bayrak: %s", v)
	}
}

// showcaseEvents writes n frozen in-person events of the tayfa with one
// verified attendance each and recomputes its statistics.
func (e *env) showcaseEvents(t *testing.T, tf, organizer, attendee id.ID, n int) {
	t.Helper()
	for i := range n {
		start := -time.Duration(10+i) * 24 * time.Hour
		ev := e.event(t, tf, organizer, eventOpts{discoverable: false, mode: "in_person", start: start, end: start + time.Hour, status: "scheduled"})
		e.rsvp(t, ev, attendee, "going", "attended")
	}
	must(t, pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		return stats.Recompute(ctx, store.New(tx), tf, e.base, nil)
	}))
}

// TestFeedShowcase (issue #267, ADR-0026 §3): the card comes with the feed
// item only from three frozen events and while the admins leave it on;
// without it the item has no showcase at all. A tayfa that is not in the
// viewer's Keşfet shows nothing, card or not.
func TestFeedShowcase(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	e.showcaseEvents(t, sc.tf, sc.admin, sc.friend, 2)
	items := e.feed(t, sc.viewer)
	if len(items) != 1 || items[0].Showcase != nil {
		t.Fatalf("iki etkinlikte kart: %+v", items)
	}

	e.showcaseEvents(t, sc.tf, sc.admin, sc.friend, 1)
	items = e.feed(t, sc.viewer)
	if len(items) != 1 || items[0].Showcase == nil {
		t.Fatalf("üç etkinlikte kart yok: %+v", items)
	}
	got := map[string]float64{}
	for _, st := range items[0].Showcase.Stats {
		got[st.Metric] = st.Value
	}
	if got["events"] != 3 || got["attended"] != 3 || got["participants"] != 1 {
		t.Fatalf("kart: %v", got)
	}

	if _, err := e.svc(t, true, 0).SetStatsShowcase(ctx, sc.admin, sc.tf, false); err != nil {
		t.Fatal(err)
	}
	if items := e.feed(t, sc.viewer); len(items) != 1 || items[0].Showcase != nil {
		t.Fatalf("gizlenmiş kart: %+v", items)
	}

	// Members do not see their own tayfa in Keşfet; a tayfa out of Keşfet
	// is not listed: the card never leaves the feed.
	_, _ = e.svc(t, true, 0).SetStatsShowcase(ctx, sc.admin, sc.tf, true)
	if items := e.feed(t, sc.friend); len(items) != 0 {
		t.Fatalf("üye kendi tayfasını gördü: %+v", items)
	}
	e.seedExec(t, `UPDATE tayfas SET visibility = 'private' WHERE id = $1`, sc.tf.PG())
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatalf("Keşfet dışı tayfa listelendi: %+v", items)
	}
}

// TestRereviewOnMetadataChange: the platform approved metadata; changed
// metadata goes back to review.
func TestRereviewOnMetadataChange(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	e.exec(t, `UPDATE tayfas SET last_activity_at = now() WHERE id = $1`, sc.tf.PG())
	if st := e.one(t, `SELECT status FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "approved" {
		t.Fatalf("ilgisiz değişiklik: %s", st)
	}
	e.exec(t, `UPDATE tayfas SET description = 'Yeni açıklama' WHERE id = $1`, sc.tf.PG())
	if st := e.one(t, `SELECT status FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "pending" {
		t.Fatalf("açıklama değişti: %s", st)
	}
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatal("yeniden incelemedeki tayfa listelendi")
	}
}

// report files a report in tf about target (an event of it, or the tayfa
// itself when target is zero, which goes to the platform at once).
func (e *env) report(t *testing.T, tf, reporter, target id.ID) {
	t.Helper()
	if target == (id.ID{}) {
		e.exec(t, `INSERT INTO reports (id, tayfa_id, reporter_id, target_type, target_id, reason, platform_only,
		        escalated_to_platform_at, escalation_reason, platform_status)
		    VALUES ($1, $2, $3, 'tayfa', $2, 'other', true, now(), 'tayfa_target', 'open')`, id.New().PG(), tf.PG(), reporter.PG())
		return
	}
	e.exec(t, `INSERT INTO reports (id, tayfa_id, reporter_id, target_type, target_id, reason) VALUES ($1, $2, $3, 'event', $4, 'fake_event')`,
		id.New().PG(), tf.PG(), reporter.PG(), target.PG())
}

// TestDropOnDiscoverMemberReport: a report by a member who came from
// Keşfet drops the tayfa; other members' reports do not.
func TestDropOnDiscoverMemberReport(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	e.report(t, sc.tf, sc.friend, sc.ev) // joined by code
	e.report(t, sc.tf, sc.friend, id.ID{})
	if st := e.one(t, `SELECT status FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "approved" {
		t.Fatalf("kodla gelen üyenin şikâyeti düşürdü: %s", st)
	}
	newcomer := e.user(t, "Yeni", "tayfa")
	e.member(t, sc.tf, newcomer, "member", "active", "discover")
	e.report(t, sc.tf, newcomer, sc.ev) // any report in the tayfa, not only about it
	if st := e.one(t, `SELECT status || '/' || drop_reason FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "dropped/member_report" {
		t.Fatalf("Keşfet üyesinin şikâyeti: %s", st)
	}
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatal("düşürülen tayfa listelendi")
	}
	// The admins see the earlier state for a day or two (the reporter's
	// anonymity, ADR-0033 §7); the platform sees the drop at once.
	if st, _ := e.svc(t, true, 0).GetTayfa(ctx, sc.admin, sc.tf); st.State != StateListed {
		t.Fatalf("maskeli durum: %+v", st)
	}
	if st, _ := e.svc(t, true, 3*24*time.Hour).GetTayfa(ctx, sc.admin, sc.tf); st.State != StateUnderReview {
		t.Fatalf("maske sonrası yöneticinin gördüğü: %+v", st)
	}
}

type noMinors struct{}

func (noMinors) IsMinor(context.Context, []id.ID) (map[id.ID]bool, error) {
	return map[id.ID]bool{}, nil
}

func (e *env) reports(t *testing.T, d time.Duration) *report.Service {
	t.Helper()
	now := e.base.Add(d)
	s, err := report.New(report.Config{Pool: e.pool, Minors: noMinors{}, Now: func() time.Time { return now }})
	must(t, err)
	return s
}

func reportTayfa(r *report.Service, user, tf id.ID) error {
	_, _, err := r.Create(ctx, user, tf, report.CreateInput{TargetType: report.TargetTayfa, TargetID: tf.String(), Reason: report.ReasonOther})
	return err
}

// TestFormerDiscoverMember (ADR-0033 §7): removing a member who came from
// Keşfet while their feedback window is open takes the tayfa out; for 30
// days after their membership ended they may still report the tayfa and
// give feedback on events they attended, and nothing else. Other former
// members may not.
func TestFormerDiscoverMember(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	o := defaultEvent()
	o.start, o.end = -3*time.Hour, -time.Hour
	past := e.event(t, sc.tf, sc.admin, o)
	newcomer := e.user(t, "Yeni", "tayfa")
	e.member(t, sc.tf, newcomer, "member", "active", "discover")
	e.rsvp(t, past, newcomer, "going", "attended")
	if n := e.one(t, `SELECT count(*)::text FROM discover_joins WHERE tayfa_id = $1 AND user_id = $2 AND left_at IS NULL`,
		sc.tf.PG(), newcomer.PG()); n != "1" {
		t.Fatalf("işaret: %s", n)
	}
	m := e.members(t, true)
	must(t, m.RemoveMember(ctx, sc.admin, sc.tf, newcomer))
	if st := e.one(t, `SELECT status || '/' || drop_reason FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "dropped/member_removed" {
		t.Fatalf("çıkarma: %s", st)
	}
	if st, _ := e.svc(t, true, 0).GetTayfa(ctx, sc.admin, sc.tf); st.State != StateUnderReview {
		t.Fatalf("yönetici kendi işlemini görür: %+v", st)
	}
	if n := e.one(t, `SELECT count(*)::text FROM discover_joins WHERE tayfa_id = $1 AND user_id = $2 AND left_at IS NOT NULL`,
		sc.tf.PG(), newcomer.PG()); n != "1" {
		t.Fatalf("ayrılış: %s", n)
	}

	s := e.svc(t, true, 0)
	if _, err := s.SetFeedback(ctx, newcomer, sc.tf, past, AnswerNotOK); err != nil {
		t.Fatalf("eski Keşfet üyesinin geri bildirimi: %v", err)
	}
	if got, err := s.GetFeedback(ctx, newcomer, sc.tf, past); err != nil || got.Answer != AnswerNotOK {
		t.Fatalf("okuma: %+v %v", got, err)
	}
	if _, err := s.SetFeedback(ctx, newcomer, sc.tf, sc.ev, AnswerOK); !errors.Is(err, apperr.ErrFeedbackClosed) {
		t.Fatalf("bitmemiş etkinlik: %v", err)
	}
	if _, err := s.GetSafetyContact(ctx, newcomer, sc.tf, sc.ev); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("tayfa içeriğine erişim: %v", err)
	}
	r := e.reports(t, 0)
	if err := reportTayfa(r, newcomer, sc.tf); err != nil {
		t.Fatalf("eski Keşfet üyesinin şikâyeti: %v", err)
	}
	if _, _, err := r.Create(ctx, newcomer, sc.tf, report.CreateInput{
		TargetType: report.TargetEvent, TargetID: past.String(), Reason: report.ReasonSpam,
	}); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("etkinlik şikâyeti: %v", err)
	}

	// After 30 days the mark no longer counts.
	if _, err := e.svc(t, true, 31*24*time.Hour).GetFeedback(ctx, newcomer, sc.tf, past); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("30 gün sonra geri bildirim: %v", err)
	}
	if err := reportTayfa(e.reports(t, 31*24*time.Hour), newcomer, sc.tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("30 gün sonra şikâyet: %v", err)
	}

	// A member who joined by code and left is not a Keşfet member.
	byCode := e.user(t, "Kodla", "tayfa")
	e.member(t, sc.tf, byCode, "member", "active", "code")
	must(t, m.LeaveTayfa(ctx, byCode, sc.tf))
	if err := reportTayfa(r, byCode, sc.tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("kodla gelen eski üye: %v", err)
	}
}

// TestDiscoverMemberLeftOrRemovedLate: leaving by oneself, or a removal
// when the member's feedback window is closed, does not drop the tayfa.
func TestDiscoverMemberLeftOrRemovedLate(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	o := defaultEvent()
	o.start, o.end = -10*24*time.Hour, -9*24*time.Hour
	old := e.event(t, sc.tf, sc.admin, o)
	m := e.members(t, true)

	leaver := e.user(t, "Ayrılan", "tayfa")
	e.member(t, sc.tf, leaver, "member", "active", "discover")
	e.rsvp(t, sc.ev, leaver, "going", "unknown")
	must(t, m.LeaveTayfa(ctx, leaver, sc.tf))

	late := e.user(t, "Eski", "tayfa")
	e.member(t, sc.tf, late, "member", "active", "discover")
	e.rsvp(t, old, late, "going", "attended")
	must(t, m.BanMember(ctx, sc.admin, sc.tf, late, ""))

	if st := e.one(t, `SELECT status FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "approved" {
		t.Fatalf("düşürüldü: %s", st)
	}
	// The ban closes the mark too.
	if n := e.one(t, `SELECT count(*)::text FROM discover_joins WHERE tayfa_id = $1 AND left_at IS NOT NULL`, sc.tf.PG()); n != "2" {
		t.Fatalf("kapanan işaret: %s", n)
	}
	// Removing a going Keşfet member before the event drops it.
	going := e.user(t, "Gidecek", "tayfa")
	e.member(t, sc.tf, going, "member", "active", "discover")
	e.rsvp(t, sc.ev, going, "going", "unknown")
	must(t, m.BanMember(ctx, sc.admin, sc.tf, going, ""))
	if st := e.one(t, `SELECT status || '/' || drop_reason FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "dropped/member_removed" {
		t.Fatalf("yaklaşan etkinlikten çıkarma: %s", st)
	}
}

// TestJoinFromDiscover: only a tayfa in the caller's feed, always a pending
// request labelled discover; the trigger refuses anything else.
func TestJoinFromDiscover(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	e.exec(t, `UPDATE tayfas SET join_policy = 'open' WHERE id = $1`, sc.tf.PG())
	m := e.members(t, true)

	// Keşfet is open to everyone (ADR-0035): a user with no friend there
	// may ask too, and it is pending like any Keşfet request.
	stranger := e.user(t, "Yabancı", "tayfa")
	if got, err := m.JoinFromDiscover(ctx, stranger, sc.tf); err != nil || got.Status != "pending" {
		t.Fatalf("arkadaşsız katılım: %+v %v", got, err)
	}
	// A block either way with an active member hides the tayfa: the
	// request reads as not found (ADR-0035 §3).
	blocked := e.user(t, "Engellenen", "tayfa")
	e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, sc.friend.PG(), blocked.PG())
	if _, err := m.JoinFromDiscover(ctx, blocked, sc.tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("engellenen katıldı: %v", err)
	}
	blocker := e.user(t, "Engelleyen", "tayfa")
	e.seedExec(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, blocker.PG(), sc.admin.PG())
	if _, err := m.JoinFromDiscover(ctx, blocker, sc.tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("engelleyen katıldı: %v", err)
	}
	// A tayfa with no event in Keşfet is not open to a request.
	e.seedExec(t, `UPDATE events SET discoverable = false WHERE id = $1`, sc.ev.PG())
	if _, err := m.JoinFromDiscover(ctx, e.user(t, "Geç", "tayfa"), sc.tf); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("Keşfet'te etkinliği olmayan tayfaya katıldı: %v", err)
	}
	e.seedExec(t, `UPDATE events SET discoverable = true WHERE id = $1`, sc.ev.PG())
	if _, err := m.JoinFromDiscover(ctx, sc.viewer, id.New()); !errors.Is(err, apperr.ErrTayfaNotFound) {
		t.Fatalf("bilinmeyen tayfa: %v", err)
	}
	got, err := m.JoinFromDiscover(ctx, sc.viewer, sc.tf)
	if err != nil || got.Status != "pending" {
		t.Fatalf("katılım: %+v %v", got, err)
	}
	if via := e.one(t, `SELECT status || '/' || joined_via FROM memberships WHERE tayfa_id = $1 AND user_id = $2`, sc.tf.PG(), sc.viewer.PG()); via != "pending/discover" {
		t.Fatalf("üyelik: %s", via)
	}
	if _, err := m.JoinFromDiscover(ctx, sc.viewer, sc.tf); !errors.Is(err, apperr.ErrAlreadyPending) {
		t.Fatalf("ikinci istek: %v", err)
	}
	// Staff see the label, members do not.
	page, err := m.ListPending(ctx, sc.admin, sc.tf, 0, "")
	if err != nil || len(page.Items) != 2 || page.Items[0].JoinedVia != "discover" || page.Items[1].JoinedVia != "discover" {
		t.Fatalf("bekleyenler: %+v %v", page, err)
	}
	_, err = m.ApproveMember(ctx, sc.admin, sc.tf, sc.viewer)
	must(t, err)
	staff, err := m.GetMember(ctx, sc.admin, sc.tf, sc.viewer)
	if err != nil || !staff.FromDiscover {
		t.Fatalf("yönetici etiketi görmedi: %+v %v", staff, err)
	}
	other, err := m.GetMember(ctx, sc.friend, sc.tf, sc.viewer)
	if err != nil || other.FromDiscover {
		t.Fatalf("üye etiketi gördü: %+v %v", other, err)
	}

	// The trigger: a discover membership is pending and only into a
	// listable tayfa, whatever the caller.
	u := e.user(t, "Doğrudan", "tayfa")
	for _, tc := range []struct{ status string }{{"active"}} {
		_, err := e.pool.Exec(ctx, `SELECT set_config('app.actor_id', $1, false)`, u.String())
		must(t, err)
		_, err = e.pool.Exec(ctx, `INSERT INTO memberships (tayfa_id, user_id, role, status, joined_via, joined_at) VALUES ($1, $2, 'member', $3, 'discover', now())`,
			sc.tf.PG(), u.PG(), tc.status)
		if err == nil {
			t.Fatalf("trigger %s Keşfet üyeliğine izin verdi", tc.status)
		}
	}
	e.exec(t, `UPDATE tayfas SET visibility = 'private' WHERE id = $1`, sc.tf.PG())
	tx, err := e.pool.Begin(ctx)
	must(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT set_config('app.actor_id', $1, true)`, u.String())
	must(t, err)
	if _, err := tx.Exec(ctx, `INSERT INTO memberships (tayfa_id, user_id, role, status, joined_via) VALUES ($1, $2, 'member', 'pending', 'discover')`,
		sc.tf.PG(), u.PG()); err == nil {
		t.Fatal("trigger gizli tayfaya Keşfet isteğine izin verdi")
	}
}

// TestFeedback: attendees of discoverable in-person events, in the window;
// a serious answer drops the tayfa.
func TestFeedback(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	o := defaultEvent()
	o.start, o.end = -3*time.Hour, -time.Hour
	past := e.event(t, sc.tf, sc.admin, o)
	e.rsvp(t, past, sc.friend, "going", "attended")
	notThere := e.user(t, "Gelmeyen", "tayfa")
	e.member(t, sc.tf, notThere, "member", "active", "code")
	e.rsvp(t, past, notThere, "going", "no_show")
	s := e.svc(t, true, 0)

	if _, err := s.SetFeedback(ctx, sc.friend, sc.tf, past, "harika"); err == nil {
		t.Fatal("geçersiz cevap kabul edildi")
	}
	if _, err := s.SetFeedback(ctx, notThere, sc.tf, past, AnswerOK); !errors.Is(err, apperr.ErrNotAttended) {
		t.Fatalf("katılmayan: %v", err)
	}
	if _, err := s.SetFeedback(ctx, sc.friend, sc.tf, sc.ev, AnswerOK); !errors.Is(err, apperr.ErrFeedbackClosed) {
		t.Fatalf("bitmemiş etkinlik: %v", err)
	}
	if _, err := e.svc(t, true, 8*24*time.Hour).SetFeedback(ctx, sc.friend, sc.tf, past, AnswerOK); !errors.Is(err, apperr.ErrFeedbackClosed) {
		t.Fatalf("7 günden sonra: %v", err)
	}
	o.discoverable = false
	plain := e.event(t, sc.tf, sc.admin, o)
	e.rsvp(t, plain, sc.friend, "going", "attended")
	if _, err := s.SetFeedback(ctx, sc.friend, sc.tf, plain, AnswerOK); !errors.Is(err, apperr.ErrFeedbackClosed) {
		t.Fatalf("Keşfet'e uygun olmayan etkinlik: %v", err)
	}

	f, err := s.SetFeedback(ctx, sc.friend, sc.tf, past, AnswerNotOK)
	if err != nil || f.Answer != AnswerNotOK {
		t.Fatalf("cevap: %+v %v", f, err)
	}
	if st := e.one(t, `SELECT status FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "approved" {
		t.Fatalf("not_ok düşürdü: %s", st)
	}
	if got, _ := s.GetFeedback(ctx, sc.friend, sc.tf, past); got.Answer != AnswerNotOK {
		t.Fatalf("okuma: %+v", got)
	}
	if got, _ := s.GetFeedback(ctx, sc.admin, sc.tf, past); got.Answer != "" {
		t.Fatalf("başkasının cevabı göründü: %+v", got)
	}
	if _, err := s.SetFeedback(ctx, sc.friend, sc.tf, past, AnswerSerious); err != nil {
		t.Fatal(err)
	}
	if st := e.one(t, `SELECT status || '/' || drop_reason FROM tayfa_discover WHERE tayfa_id = $1`, sc.tf.PG()); st != "dropped/negative_feedback" {
		t.Fatalf("ciddi cevap: %s", st)
	}
	// Out of the feed at once; the admins see the change only after the
	// feedback window closes, so it does not point at an attendee.
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatal("düşürülen tayfa listelendi")
	}
	if st, _ := s.GetTayfa(ctx, sc.admin, sc.tf); st.State != StateListed {
		t.Fatalf("pencere içinde yöneticinin gördüğü: %+v", st)
	}
	if st, _ := e.svc(t, true, 6*24*time.Hour).GetTayfa(ctx, sc.admin, sc.tf); st.State != StateListed {
		t.Fatalf("pencere kapanmadan: %+v", st)
	}
	if st, _ := e.svc(t, true, 9*24*time.Hour).GetTayfa(ctx, sc.admin, sc.tf); st.State != StateUnderReview {
		t.Fatalf("pencere kapandıktan sonra: %+v", st)
	}
	// Turning the setting off and on again shows nothing new either.
	_, _ = s.SetTayfa(ctx, sc.admin, sc.tf, false)
	if st, err := s.SetTayfa(ctx, sc.admin, sc.tf, true); err != nil || st.State != StateListed {
		t.Fatalf("yeniden açılış: %+v %v", st, err)
	}
	// Turning the events module off does not silence feedback.
	e.seedExec(t, `UPDATE tayfa_modules SET enabled = false WHERE tayfa_id = $1 AND module = 'events'`, sc.tf.PG())
	if _, err := s.SetFeedback(ctx, sc.friend, sc.tf, past, AnswerOK); err != nil {
		t.Fatalf("modül kapalıyken: %v", err)
	}
}

// TestSafetyContact: a going participant chooses one friend; the share is
// visible to that friend alone, without coordinates.
func TestSafetyContact(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	s := e.svc(t, true, 0)
	contact := e.user(t, "Anne", "tayfa")
	e.friends(t, sc.friend, contact)
	notFriend := e.user(t, "Yabancı", "tayfa")

	if _, err := s.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, notFriend, 0); !errors.Is(err, apperr.ErrNotFriends) {
		t.Fatalf("arkadaş olmayan: %v", err)
	}
	if _, err := s.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, sc.friend, 0); !errors.Is(err, apperr.ErrNotFriends) {
		t.Fatalf("kendisi: %v", err)
	}
	if _, err := s.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 10); err == nil {
		t.Fatal("15 dakikadan kısa tolerans kabul edildi")
	}
	if _, err := s.SetSafetyContact(ctx, sc.admin, sc.tf, sc.ev, contact, 0); !errors.Is(err, apperr.ErrEventNotGoing) {
		t.Fatalf("gitmeyen: %v", err)
	}
	c, err := s.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 0)
	if err != nil || c.Contact.ID != contact || c.Contact.DisplayName != "Anne" || c.GraceMinutes != DefaultGrace {
		t.Fatalf("seçim: %+v %v", c, err)
	}
	shares, err := s.ListSafetyShares(ctx, contact)
	if err != nil || len(shares) != 1 || shares[0].Participant.ID != sc.friend || shares[0].Participant.DisplayName != "Ayşe" ||
		shares[0].GraceMinutes != DefaultGrace || shares[0].State != ShareNotReturned ||
		!shares[0].StartsAt.Equal(e.base.Add(48*time.Hour)) || !shares[0].EndsAt.Equal(e.base.Add(50*time.Hour)) {
		t.Fatalf("paylaşımlar: %+v %v", shares, err)
	}
	for _, u := range []id.ID{sc.viewer, notFriend, sc.admin} {
		if other, _ := s.ListSafetyShares(ctx, u); len(other) != 0 {
			t.Fatalf("başkası paylaşımı gördü: %+v", other)
		}
	}
	// The contact sees the least (platform owner, 2026-11-16): who, the
	// time range and the state; no tayfa, event, place or coordinates.
	typ := reflect.TypeOf(Share{})
	for i := range typ.NumField() {
		n := strings.ToLower(typ.Field(i).Name)
		for _, bad := range []string{"tayfa", "event", "title", "meeting", "point", "city", "district", "lat", "lng", "description"} {
			if strings.Contains(n, bad) {
				t.Errorf("Share alanı %s", typ.Field(i).Name)
			}
		}
	}
	e.exec(t, `UPDATE event_safety_contacts SET alert_sent_at = now() WHERE event_id = $1`, sc.ev.PG())
	if got, _ := s.ListSafetyShares(ctx, contact); len(got) != 1 || got[0].State != ShareAlertSent {
		t.Fatalf("alarm durumu: %+v", got)
	}
	e.exec(t, `UPDATE event_safety_contacts SET returned_at = now() WHERE event_id = $1`, sc.ev.PG())
	if got, _ := s.ListSafetyShares(ctx, contact); len(got) != 1 || got[0].State != ShareReturned {
		t.Fatalf("döndü durumu: %+v", got)
	}
	e.exec(t, `UPDATE event_safety_contacts SET returned_at = NULL, alert_sent_at = NULL WHERE event_id = $1`, sc.ev.PG())
	got, err := s.MarkReturned(ctx, sc.friend, sc.tf, sc.ev)
	if err != nil || got.ReturnedAt.IsZero() {
		t.Fatalf("döndüm: %+v %v", got, err)
	}
	// Only one's own row: someone else has none to mark.
	if _, err := s.MarkReturned(ctx, sc.viewer, sc.tf, sc.ev); !errors.Is(err, apperr.ErrSafetyContactNotFound) {
		t.Fatalf("üye olmayan döndüm dedi: %v", err)
	}
	must(t, s.ClearSafetyContact(ctx, sc.friend, sc.tf, sc.ev))
	if _, err := s.MarkReturned(ctx, sc.friend, sc.tf, sc.ev); !errors.Is(err, apperr.ErrSafetyContactNotFound) {
		t.Fatalf("seçilmeden döndüm: %v", err)
	}
	// An online event, or one that ended, takes no safety contact.
	o := defaultEvent()
	o.mode = "online"
	online := e.event(t, sc.tf, sc.admin, o)
	e.rsvp(t, online, sc.friend, "going", "unknown")
	if _, err := s.SetSafetyContact(ctx, sc.friend, sc.tf, online, contact, 0); !errors.Is(err, apperr.ErrSafetyContactClosed) {
		t.Fatalf("çevrim içi: %v", err)
	}
	if _, err := e.svc(t, true, 51*time.Hour).SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 0); !errors.Is(err, apperr.ErrSafetyContactClosed) {
		t.Fatalf("bitmiş: %v", err)
	}
}

// TestSafetyNetClosing (ADR-0033 §10): "I'm back" and removing the
// contact work with the flag off and after leaving the tayfa; once the
// alert went out the contact cannot be removed.
func TestSafetyNetClosing(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	contact := e.user(t, "Anne", "tayfa")
	e.friends(t, sc.friend, contact)
	on, off := e.svc(t, true, 0), e.svc(t, false, 0)
	if _, err := on.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 0); err != nil {
		t.Fatal(err)
	}
	if got, err := off.MarkReturned(ctx, sc.friend, sc.tf, sc.ev); err != nil || got.ReturnedAt.IsZero() {
		t.Fatalf("bayrak kapalıyken döndüm: %+v %v", got, err)
	}
	// The wrong tayfa finds nothing.
	other, _ := e.listedTayfa(t, 5)
	if _, err := off.MarkReturned(ctx, sc.friend, other, sc.ev); !errors.Is(err, apperr.ErrSafetyContactNotFound) {
		t.Fatalf("başka tayfa: %v", err)
	}
	must(t, off.ClearSafetyContact(ctx, sc.friend, sc.tf, sc.ev))
	if n := e.one(t, `SELECT count(*)::text FROM event_safety_contacts WHERE event_id = $1`, sc.ev.PG()); n != "0" {
		t.Fatalf("bayrak kapalıyken kaldırma: %s", n)
	}

	if _, err := on.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 0); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE event_safety_contacts SET alert_sent_at = now() WHERE event_id = $1`, sc.ev.PG())
	if err := on.ClearSafetyContact(ctx, sc.friend, sc.tf, sc.ev); !errors.Is(err, apperr.ErrSafetyContactClosed) {
		t.Fatalf("alarmdan sonra kaldırma: %v", err)
	}
	e.exec(t, `UPDATE event_safety_contacts SET alert_sent_at = NULL WHERE event_id = $1`, sc.ev.PG())
	// After leaving the tayfa the row can still be closed.
	must(t, e.members(t, true).LeaveTayfa(ctx, sc.friend, sc.tf))
	if _, err := off.MarkReturned(ctx, sc.friend, sc.tf, sc.ev); err != nil {
		t.Fatalf("ayrıldıktan sonra döndüm: %v", err)
	}
	must(t, off.ClearSafetyContact(ctx, sc.friend, sc.tf, sc.ev))
}

// TestSafetyContactReadFlagOff (issue #221, ADR-0033 §10): with
// SAFETY_CONTACT_ENABLED off the caller reads their own existing row and
// marks "I'm back"; a new row is refused; nobody reads another person's
// row, and the wrong tayfa finds nothing.
func TestSafetyContactReadFlagOff(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	contact := e.user(t, "Anne", "tayfa")
	e.friends(t, sc.friend, contact)
	e.friends(t, sc.admin, contact)
	on, off := e.svc(t, true, 0), e.svcFlags(t, true, false, 0)
	if _, err := on.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 30); err != nil {
		t.Fatal(err)
	}

	got, err := off.GetSafetyContact(ctx, sc.friend, sc.tf, sc.ev)
	if err != nil || got.Contact.ID != contact || got.Contact.DisplayName != "Anne" || got.GraceMinutes != 30 || !got.ReturnedAt.IsZero() {
		t.Fatalf("bayrak kapalıyken okuma: %+v %v", got, err)
	}
	if got, err := off.MarkReturned(ctx, sc.friend, sc.tf, sc.ev); err != nil || got.ReturnedAt.IsZero() {
		t.Fatalf("bayrak kapalıyken döndüm: %+v %v", got, err)
	}
	if got, err := off.GetSafetyContact(ctx, sc.friend, sc.tf, sc.ev); err != nil || got.ReturnedAt.IsZero() {
		t.Fatalf("döndükten sonra okuma: %+v %v", got, err)
	}

	// A new row, or changing the existing one, needs the flag.
	if _, err := off.SetSafetyContact(ctx, sc.admin, sc.tf, sc.ev, contact, 0); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("bayrak kapalıyken yeni kayıt: %v", err)
	}
	if _, err := off.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 60); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("bayrak kapalıyken değiştirme: %v", err)
	}
	if n := e.one(t, `SELECT count(*)::text FROM event_safety_contacts WHERE event_id = $1`, sc.ev.PG()); n != "1" {
		t.Fatalf("kayıt sayısı: %s", n)
	}

	// Another person's row is never read: not the contact, not another
	// member, not someone outside the tayfa; and not through another tayfa.
	for _, u := range []id.ID{contact, sc.admin, sc.viewer} {
		if got, err := off.GetSafetyContact(ctx, u, sc.tf, sc.ev); err == nil || got.Contact.ID != (id.ID{}) {
			t.Fatalf("başkasının kaydı okundu (%v): %+v", u, got)
		}
		if got, err := on.GetSafetyContact(ctx, u, sc.tf, sc.ev); got.Contact.ID != (id.ID{}) {
			t.Fatalf("bayrak açıkken başkasının kaydı okundu (%v): %+v %v", u, got, err)
		}
	}
	other, _ := e.listedTayfa(t, 5)
	if _, err := off.GetSafetyContact(ctx, sc.friend, other, sc.ev); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("başka tayfa, bayrak kapalı: %v", err)
	}
	if got, err := on.GetSafetyContact(ctx, sc.friend, other, sc.ev); err == nil || got.Contact.ID != (id.ID{}) {
		t.Fatalf("başka tayfa, bayrak açık: %+v %v", got, err)
	}

	// After leaving the tayfa the own row is still read and closable.
	must(t, e.members(t, true).LeaveTayfa(ctx, sc.friend, sc.tf))
	if got, err := off.GetSafetyContact(ctx, sc.friend, sc.tf, sc.ev); err != nil || got.Contact.ID != contact {
		t.Fatalf("ayrıldıktan sonra okuma: %+v %v", got, err)
	}
	must(t, off.ClearSafetyContact(ctx, sc.friend, sc.tf, sc.ev))
	if _, err := off.GetSafetyContact(ctx, sc.friend, sc.tf, sc.ev); !errors.Is(err, apperr.ErrFeatureDisabled) {
		t.Fatalf("kaldırıldıktan sonra okuma: %v", err)
	}
}

// TestStaleSafetyShares: a share disappears from the contact's list when
// it no longer holds.
func TestStaleSafetyShares(t *testing.T) {
	e := setup(t)
	for name, change := range map[string]func(t *testing.T, sc scenario, contact id.ID){
		"gitmiyor": func(t *testing.T, sc scenario, _ id.ID) {
			e.seedExec(t, `UPDATE event_rsvps SET status = 'not_going' WHERE event_id = $1 AND user_id = $2`, sc.ev.PG(), sc.friend.PG())
		},
		"artık arkadaş değil": func(t *testing.T, sc scenario, contact id.ID) {
			e.seedExec(t, `DELETE FROM friendships WHERE $1 IN (user_low_id, user_high_id) AND $2 IN (user_low_id, user_high_id)`,
				sc.friend.PG(), contact.PG())
		},
		"tayfadan ayrıldı": func(t *testing.T, sc scenario, _ id.ID) {
			e.seedExec(t, `DELETE FROM memberships WHERE tayfa_id = $1 AND user_id = $2`, sc.tf.PG(), sc.friend.PG())
		},
		"etkinlik iptal": func(t *testing.T, sc scenario, _ id.ID) {
			e.seedExec(t, `UPDATE events SET status = 'cancelled', cancelled_at = now(), cancel_reason = 'x' WHERE id = $1`, sc.ev.PG())
		},
		"etkinlik silindi": func(t *testing.T, sc scenario, _ id.ID) {
			e.seedExec(t, `UPDATE events SET deleted_at = now() WHERE id = $1`, sc.ev.PG())
		},
		"tayfa askıda": func(t *testing.T, sc scenario, _ id.ID) {
			e.seedExec(t, `UPDATE tayfas SET suspended_at = now(), suspended_reason = 'inceleme', suspended_by = $2 WHERE id = $1`, sc.tf.PG(), id.New().PG())
		},
	} {
		t.Run(name, func(t *testing.T) {
			sc := e.scenario(t)
			contact := e.user(t, "Anne", "tayfa")
			e.friends(t, sc.friend, contact)
			s := e.svc(t, true, 0)
			if _, err := s.SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 0); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.ListSafetyShares(ctx, contact); len(got) != 1 {
				t.Fatalf("başta: %d", len(got))
			}
			change(t, sc, contact)
			if got, err := s.ListSafetyShares(ctx, contact); err != nil || len(got) != 0 {
				t.Fatalf("bayat paylaşım göründü: %+v %v", got, err)
			}
		})
	}
}

// TestExportAndAccountDeletion: export holds one's own rows; account
// deletion removes feedback and safety contacts both ways.
func TestExportAndAccountDeletion(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	contact := e.user(t, "Anne", "tayfa")
	e.friends(t, sc.friend, contact)
	_, err := e.svc(t, true, 0).SetSafetyContact(ctx, sc.friend, sc.tf, sc.ev, contact, 30)
	must(t, err)
	q := store.New(e.pool)
	rows, err := q.ExportDiscover(ctx, store.ExportDiscoverParams{UserID: sc.friend.PG(), After: id.ID{}.PG(), N: 10})
	if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].Data), contact.String()) {
		t.Fatalf("dışa aktarma: %v %v", rows, err)
	}
	if rows, _ := q.ExportDiscover(ctx, store.ExportDiscoverParams{UserID: contact.PG(), After: id.ID{}.PG(), N: 10}); len(rows) != 0 {
		t.Fatalf("güvenlik kişisinin dışa aktarımında başkasının verisi: %v", rows)
	}
	must(t, q.DeleteUserSafetyContacts(ctx, contact.PG()))
	if n := e.one(t, `SELECT count(*)::text FROM event_safety_contacts`); n != "0" {
		t.Fatalf("hesap silmede güvenlik kişisi kaldı: %s", n)
	}

	// The Keşfet join mark is the user's own data.
	newcomer := e.user(t, "Yeni", "tayfa")
	e.member(t, sc.tf, newcomer, "member", "active", "discover")
	rows, err = q.ExportDiscover(ctx, store.ExportDiscoverParams{UserID: newcomer.PG(), After: id.ID{}.PG(), N: 10})
	if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].Data), `"discover_joins": [{`) ||
		!strings.Contains(string(rows[0].Data), sc.tf.String()) {
		t.Fatalf("işaretin dışa aktarımı: %s %v", rows, err)
	}
	must(t, q.DeleteUserDiscoverJoins(ctx, newcomer.PG()))
	if n := e.one(t, `SELECT count(*)::text FROM discover_joins`); n != "0" {
		t.Fatalf("hesap silmede işaret kaldı: %s", n)
	}
}

// TestNoAgeSignalToStaff (ADR-0035 §5; platform owner 2026-11-17): a
// Keşfet join request and its approval never show the tayfa's staff an
// age, "under 18" or any such mark. The types staff read (the app's member
// and join request, the gRPC messages and the feed item) have no field for
// it, and the request path never asks identity (MinorService) about the
// caller: a change adding one fails here.
func TestNoAgeSignalToStaff(t *testing.T) {
	ageLike := regexp.MustCompile(`(?i)(minor|birth|adult|under_?18|over_?18|^age$|_age$|[a-z]Age$)`)
	var types []reflect.Type
	for _, v := range []any{membership.Member{}, membership.Pending{}, Item{}, Person{}} {
		types = append(types, reflect.TypeOf(v))
	}
	for _, typ := range types {
		for i := range typ.NumField() {
			if n := typ.Field(i).Name; ageLike.MatchString(n) {
				t.Errorf("%s.%s yaşa dair bir alan", typ.Name(), n)
			}
		}
	}
	for _, m := range []proto.Message{&corev1.Membership{}, &corev1.PendingMember{}, &corev1.JoinFromDiscoverResponse{}, &corev1.DiscoverItem{}, &corev1.DiscoverPerson{}} {
		fields := m.ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			if n := string(fields.Get(i).Name()); ageLike.MatchString(n) {
				t.Errorf("%s.%s yaşa dair bir alan", m.ProtoReflect().Descriptor().Name(), n)
			}
		}
	}
	// membership.Config has no identity minor client: the join path cannot
	// ask about age.
	cfg := reflect.TypeOf(membership.Config{})
	for i := range cfg.NumField() {
		if f := cfg.Field(i); ageLike.MatchString(f.Name) || strings.Contains(strings.ToLower(f.Type.String()), "minor") {
			t.Errorf("membership.Config.%s yaş bilgisine erişim", f.Name)
		}
	}
}

// TestModerationFlagHides (issue #372, ADR-0047): an open term flag on the
// event, or on its tayfa, keeps the event out of Keşfet until the panel
// closes the flag.
func TestModerationFlagHides(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("işaretsiz öğe: %d", len(items))
	}
	flag := id.New()
	e.seedExec(t, `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, event_id, categories) VALUES ($1, 'event', $3, $2, $3, ARRAY['other'])`,
		flag.PG(), sc.tf.PG(), sc.ev.PG())
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatalf("işaretli etkinlik Keşfet'te: %+v", items)
	}
	e.seedExec(t, `UPDATE moderation_flags SET status = 'cleared', decided_at = now() WHERE id = $1`, flag.PG())
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("kapanan işaretten sonra öğe: %d", len(items))
	}
	tayfaFlag := id.New()
	e.seedExec(t, `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'tayfa', $2, $2, ARRAY['gambling'])`, tayfaFlag.PG(), sc.tf.PG())
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatalf("tayfası işaretli etkinlik Keşfet'te: %+v", items)
	}
	e.seedExec(t, `UPDATE moderation_flags SET status = 'actioned', decided_at = now() WHERE id = $1`, tayfaFlag.PG())
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("kapanan tayfa işaretinden sonra öğe: %d", len(items))
	}
	// The second stage's flags never touch Keşfet (ADR-0047 "Ek: ikinci
	// aşama"): neither the home countdown's (whose target is the tayfa's
	// ID) nor an event item's.
	e.seedExec(t, `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'home_countdown', $2, $2, ARRAY['other'])`,
		id.New().PG(), sc.tf.PG())
	e.seedExec(t, `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, event_id, categories) VALUES ($1, 'event_guest', $2, $3, $4, ARRAY['other'])`,
		id.New().PG(), id.New().PG(), sc.tf.PG(), sc.ev.PG())
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("ikinci aşama işareti Keşfet'i etkiledi: %d", len(items))
	}
}

// TestBehaviorFlagHides (T-15, ADR-0048; the platform owner's decision of
// 2026-12-01): an open behavior flag on the tayfa keeps its events out of
// Keşfet until the panel closes it; a user flag, even on the organizer,
// hides nothing.
func TestBehaviorFlagHides(t *testing.T) {
	e := setup(t)
	sc := e.scenario(t)
	userFlag := id.New()
	e.seedExec(t, `INSERT INTO behavior_flags (id, target_type, target_id, signals, reporters)
		SELECT $1, 'user', created_by, ARRAY['reports'], 3 FROM events WHERE id = $2`, userFlag.PG(), sc.ev.PG())
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("kişi işaretiyle öğe: %d", len(items))
	}
	flag := id.New()
	e.seedExec(t, `INSERT INTO behavior_flags (id, target_type, target_id, tayfa_id, signals, departures)
		VALUES ($1, 'tayfa', $2, $2, ARRAY['departures'], 5)`, flag.PG(), sc.tf.PG())
	if items := e.feed(t, sc.viewer); len(items) != 0 {
		t.Fatalf("tayfası işaretli etkinlik Keşfet'te: %+v", items)
	}
	e.seedExec(t, `UPDATE behavior_flags SET status = 'cleared', decided_at = now() WHERE id = $1`, flag.PG())
	if items := e.feed(t, sc.viewer); len(items) != 1 {
		t.Fatalf("kapanan işaretten sonra öğe: %d", len(items))
	}
}
