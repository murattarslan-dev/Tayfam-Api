package jobs

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/legalhold"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/report"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// hold places a legal hold on a content row of tf for days days from
// e.base, with the parent the database finds for it.
func (e *env) hold(t *testing.T, tf id.ID, targetType string, target id.ID, days int) id.ID {
	t.Helper()
	q := store.New(e.pool)
	h := legalhold.Hold{TargetType: targetType, Target: target, Tayfa: tf}
	if targetType != legalhold.TargetTayfa {
		c, err := q.LegalHoldContent(ctx, store.LegalHoldContentParams{ID: target.PG(), TargetType: targetType})
		must(t, err)
		if c.ParentID.Valid {
			h.Parent = id.ID(c.ParentID.Bytes)
		}
	}
	hid, created, err := legalhold.Place(ctx, q, h, legalhold.CategoryOther, legalhold.SourcePanel, e.base, days)
	must(t, err)
	if !created {
		t.Fatalf("%s bekletmesi açılmadı", targetType)
	}
	return hid
}

// TestPurgeSkipsLegalHolds (issue #378, ADR-0049): a held tayfa, a tayfa
// with held content, held content and the parent of held content are not
// purged; once the hold expires, the next purge takes them.
func TestPurgeSkipsLegalHolds(t *testing.T) {
	e := setup(t)
	deleted := pgtype.Timestamptz{Time: e.base.Add(-RetentionPeriod), Valid: true}

	// A whole tayfa held, and a tayfa with one held announcement: neither
	// goes.
	heldTayfa, _ := e.newTayfa(t)
	e.hold(t, heldTayfa, legalhold.TargetTayfa, heldTayfa, legalhold.DefaultDays)
	e.content(t, heldTayfa, deleted)
	innerHeld, _ := e.newTayfa(t)
	inner := e.content(t, innerHeld, pgtype.Timestamptz{})
	e.hold(t, innerHeld, "announcement", inner["announcements"], legalhold.DefaultDays)
	for _, tf := range []id.ID{heldTayfa, innerHeld} {
		e.exec(t, `UPDATE tayfas SET deleted_at = $2 WHERE id = $1`, tf.PG(), e.base.Add(-RetentionPeriod))
	}

	// In a live tayfa: the held announcement and album photo stay, the
	// other old rows go. An answer under a deleted question is held: the
	// question stays as its parent.
	live, _ := e.newTayfa(t)
	old := e.content(t, live, deleted)
	shortHold := e.hold(t, live, "announcement", old["announcements"], 1)
	e.hold(t, live, "event_photo", old["event_photos"], legalhold.DefaultDays)
	author := id.New()
	answer := id.New()
	e.exec(t, `INSERT INTO answers (id, question_id, tayfa_id, author_id, body, client_request_id, deleted_at) VALUES ($1, $2, $3, $4, 'Cevap', $5, $6)`,
		answer.PG(), old["questions"].PG(), live.PG(), author.PG(), id.New().PG(), deleted)
	e.hold(t, live, "answer", answer, legalhold.DefaultDays)

	// Of the 7 old rows of the live tayfa, the announcement, the photo and
	// the question stay; old's answer row (under the live question) goes.
	run(t, "kalıcı silme", e.at(t, 0).Purge, 4)
	for _, tf := range []id.ID{heldTayfa, innerHeld} {
		if n := e.count(t, `SELECT count(*) FROM tayfas WHERE id = $1`, tf.PG()); n != 1 {
			t.Error("bekletmedeki tayfa kalıcı silindi")
		}
	}
	for _, table := range []string{"announcements", "event_photos", "questions"} {
		if !e.exists(t, table, old[table]) {
			t.Errorf("%s: bekletmedeki satır kalıcı silindi", table)
		}
	}
	for _, table := range []string{"answers", "polls", "events", "event_log_entries"} {
		if e.exists(t, table, old[table]) {
			t.Errorf("%s: bekletmede olmayan satır duruyor", table)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM answers WHERE id = $1`, answer.PG()); n != 1 {
		t.Error("bekletmedeki cevap kalıcı silindi")
	}
	if n := e.count(t, `SELECT count(*) FROM uploads WHERE attached_id = $1 AND status = 'deleting'`, old["event_photos"].PG()); n != 0 {
		t.Error("bekletmedeki fotoğrafın dosyası silme kuyruğunda")
	}

	// Two days later the one-day hold has expired: it ends, and the
	// announcement goes with the next purge.
	later := e.at(t, 2*day)
	run(t, "bekletme süresi", later.ExpireLegalHolds, 1)
	if n := e.count(t, `SELECT count(*) FROM legal_holds WHERE release_kind = 'expired'`); n != 1 {
		t.Errorf("süresi dolan bekletme %d", n)
	}
	run(t, "kalıcı silme (süre doldu)", later.Purge, 1)
	if e.exists(t, "announcements", old["announcements"]) {
		t.Error("süresi dolan bekletmenin duyurusu duruyor")
	}
	// A year after it ended, the hold record goes.
	_, err := e.at(t, 2*day+legalhold.EndedRetention-day).ExpireLegalHolds(ctx)
	must(t, err)
	if n := e.count(t, `SELECT count(*) FROM legal_holds WHERE id = $1`, shortHold.PG()); n != 1 {
		t.Error("biten bekletme bir yıl dolmadan silindi")
	}
	_, err = e.at(t, 2*day+legalhold.EndedRetention).ExpireLegalHolds(ctx)
	must(t, err)
	if n := e.count(t, `SELECT count(*) FROM legal_holds WHERE id = $1`, shortHold.PG()); n != 0 {
		t.Error("biten bekletme bir yıl sonra duruyor")
	}
}

// TestReportRetentionSkipsLegalHolds (ADR-0049): a resolved report under a
// legal hold outlives the one-year retention; once released, it goes.
func TestReportRetentionSkipsLegalHolds(t *testing.T) {
	e := setup(t)
	tf, _ := e.newTayfa(t)
	member := e.seed(t, tf, "member")
	reports := make([]id.ID, 2)
	for i := range reports {
		reports[i] = id.New()
		e.exec(t, `INSERT INTO reports (id, tayfa_id, reporter_id, target_type, target_id, reason, status, resolution, handled_at, created_at)
		    VALUES ($1, $2, $3, 'user', $4, 'harassment', 'resolved', 'dismissed', $5, $5)`,
			reports[i].PG(), tf.PG(), id.New().PG(), member.PG(), e.base.Add(-report.Retention-day))
	}
	q := store.New(e.pool)
	h, err := legalhold.ForReport(ctx, q, reports[0])
	must(t, err)
	if h.TargetType != legalhold.TargetReport || h.Target != reports[0] || h.Report != reports[0] || h.Tayfa != tf {
		t.Fatalf("kullanıcı şikâyetinin bekletmesi = %+v", h)
	}
	hold, _, err := legalhold.Place(ctx, q, h, legalhold.CategoryViolence, legalhold.SourcePanel, e.base, legalhold.DefaultDays)
	must(t, err)

	n, err := e.at(t, 0).ExpireRecords(ctx)
	must(t, err)
	if n < 1 {
		t.Fatalf("saklama işi %d satır", n)
	}
	if c := e.count(t, `SELECT count(*) FROM reports WHERE id = $1`, reports[0].PG()); c != 1 {
		t.Error("bekletmedeki şikâyet silindi")
	}
	if c := e.count(t, `SELECT count(*) FROM reports WHERE id = $1`, reports[1].PG()); c != 0 {
		t.Error("bekletmede olmayan eski şikâyet duruyor")
	}
	e.exec(t, `UPDATE legal_holds SET released_at = $2, release_kind = 'panel' WHERE id = $1`, hold.PG(), e.base)
	_, err = e.at(t, time.Minute).ExpireRecords(ctx)
	must(t, err)
	if c := e.count(t, `SELECT count(*) FROM reports WHERE id = $1`, reports[0].PG()); c != 0 {
		t.Error("bekletmesi kalkan eski şikâyet duruyor")
	}
}
