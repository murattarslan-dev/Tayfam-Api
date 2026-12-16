package store

import (
	"context"
	"testing"

	coredb "github.com/murattarslan-dev/tayfam-api/db/core"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// 00072 (issue #372, ADR-0047 "Ek: ikinci aşama") gives moderation_flags a
// target type. The test database is migrated while empty, so the change is
// replayed on rows: back to the first stage's shape, flags in, forward, and
// back again.
func TestModerationFlagTargetsMigration(t *testing.T) {
	pool, _ := setup(t)
	admin := adminOf(t, pool)
	ctx := context.Background()
	up, down := migrationParts(t, coredb.Migrations(), "00072_moderation_flag_targets.sql")
	tayfa := newTayfa(t, pool, id.New(), tayfaOpts{})
	ev, err := insertEvent(ctx, pool, tayfa, "fishing", "in_person", nil)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) error {
		t.Helper()
		_, err := admin.Exec(ctx, sql, args...)
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	scalar := func(sql string, args ...any) string {
		t.Helper()
		var s string
		must(admin.QueryRow(ctx, sql, args...).Scan(&s))
		return s
	}

	must(exec(down))
	must(exec(`INSERT INTO moderation_flags (id, tayfa_id, categories) VALUES ($1, $2, ARRAY['other'])`, id.New().PG(), tayfa.PG()))
	must(exec(`INSERT INTO moderation_flags (id, tayfa_id, event_id, categories) VALUES ($1, $2, $3, ARRAY['drugs'])`, id.New().PG(), tayfa.PG(), ev.PG()))
	must(exec(up))
	if got := scalar(`SELECT string_agg(target_type || '=' || (target_id = coalesce(event_id, tayfa_id))::text, ',' ORDER BY target_type) FROM moderation_flags`); got != "event=true,tayfa=true" {
		t.Fatalf("taşınan işaretler: %s", got)
	}

	// The kinds and their context: a garage vehicle has no tayfa, every
	// other kind has one; an event item has its event.
	for _, c := range []struct {
		name  string
		sql   string
		args  []any
		valid bool
	}{
		{"garaj aracı", `INSERT INTO moderation_flags (id, target_type, target_id, categories) VALUES ($1, 'garage_vehicle', $2, ARRAY['other'])`, []any{id.New().PG(), id.New().PG()}, true},
		{"tayfalı garaj aracı", `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'garage_vehicle', $2, $3, ARRAY['other'])`, []any{id.New().PG(), id.New().PG(), tayfa.PG()}, false},
		{"tayfasız soru", `INSERT INTO moderation_flags (id, target_type, target_id, categories) VALUES ($1, 'question', $2, ARRAY['other'])`, []any{id.New().PG(), id.New().PG()}, false},
		{"etkinliksiz misafir", `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'event_guest', $2, $3, ARRAY['other'])`, []any{id.New().PG(), id.New().PG(), tayfa.PG()}, false},
		{"başka hedefli geri sayım", `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'home_countdown', $2, $3, ARRAY['other'])`, []any{id.New().PG(), id.New().PG(), tayfa.PG()}, false},
		{"geri sayım", `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'home_countdown', $2, $2, ARRAY['other'])`, []any{id.New().PG(), tayfa.PG()}, true},
		{"bilinmeyen tür", `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'chat_message', $2, $3, ARRAY['other'])`, []any{id.New().PG(), id.New().PG(), tayfa.PG()}, false},
	} {
		if err := exec(c.sql, c.args...); (err == nil) != c.valid {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// One open flag per target: the countdown's and the tayfa's share the
	// tayfa's ID but not the kind.
	if err := exec(`INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories) VALUES ($1, 'home_countdown', $2, $2, ARRAY['other'])`, id.New().PG(), tayfa.PG()); err == nil {
		t.Fatal("aynı hedefe ikinci açık işaret")
	}

	must(exec(down))
	if got := scalar(`SELECT count(*)::text FROM moderation_flags`); got != "2" {
		t.Fatalf("geri almadan sonra işaret: %s", got)
	}
	must(exec(up))
}

// 00078 (issue #416, ADR-0047 "Ek: anket seçenekleri ve Soru-Cevap
// etiketleri") adds a tayfa poll's options ('poll') and a Soru-Cevap tag
// ('tag'): both need a tayfa and no event. Down deletes their flags.
func TestModerationFlagPollTagMigration(t *testing.T) {
	pool, _ := setup(t)
	admin := adminOf(t, pool)
	ctx := context.Background()
	up, down := migrationParts(t, coredb.Migrations(), "00078_moderation_flag_poll_tag.sql")
	tayfa := newTayfa(t, pool, id.New(), tayfaOpts{})
	ev, err := insertEvent(ctx, pool, tayfa, "fishing", "in_person", nil)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) error {
		t.Helper()
		_, err := admin.Exec(ctx, sql, args...)
		return err
	}
	count := func() int {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM moderation_flags`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	insert := `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, event_id, categories) VALUES ($1, $2, $3, $4, $5, ARRAY['other'])`
	for _, c := range []struct {
		name  string
		kind  string
		tayfa any
		event any
		valid bool
	}{
		{"anket", "poll", tayfa.PG(), nil, true},
		{"etiket", "tag", tayfa.PG(), nil, true},
		{"tayfasız anket", "poll", nil, nil, false},
		{"tayfasız etiket", "tag", nil, nil, false},
		{"etkinlikli anket", "poll", tayfa.PG(), ev.PG(), false},
		{"etkinlikli etiket", "tag", tayfa.PG(), ev.PG(), false},
	} {
		if err := exec(insert, id.New().PG(), c.kind, id.New().PG(), c.tayfa, c.event); (err == nil) != c.valid {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if n := count(); n != 2 {
		t.Fatalf("işaret sayısı: %d", n)
	}
	if err := exec(insert, id.New().PG(), "question", id.New().PG(), tayfa.PG(), nil); err != nil {
		t.Fatal(err)
	}

	if err := exec(down); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("geri almadan sonra işaret: %d (yalnızca soru kalmalı)", n)
	}
	if err := exec(insert, id.New().PG(), "poll", id.New().PG(), tayfa.PG(), nil); err == nil {
		t.Fatal("geri almadan sonra 'poll' türü kabul edildi")
	}
	if err := exec(up); err != nil {
		t.Fatal(err)
	}
}
