package jobs

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/legalhold"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/moderation"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// modFlag writes a term check flag; decided is zero for an open flag.
func (e *env) modFlag(t *testing.T, targetType string, target, tf id.ID, status string, decided time.Time) id.ID {
	t.Helper()
	f := id.New()
	tayfa := pgtype.UUID{}
	if tf != (id.ID{}) {
		tayfa = tf.PG()
	}
	at := pgtype.Timestamptz{}
	if !decided.IsZero() {
		at = pgtype.Timestamptz{Time: decided, Valid: true}
	}
	e.exec(t, `INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, categories, status, created_at, updated_at, decided_at)
	    VALUES ($1, $2, $3, $4, '{gambling}', $5, $6, $6, $7)`,
		f.PG(), targetType, target.PG(), tayfa, status, e.base.Add(-400*day), at)
	return f
}

func (e *env) modStatus(t *testing.T, f id.ID) string {
	t.Helper()
	var s string
	if err := e.pool.QueryRow(ctx, `SELECT status FROM moderation_flags WHERE id = $1`, f.PG()).Scan(&s); err != nil {
		return "yok"
	}
	return s
}

// TestExpireModerationFlags (T-56, T-61; ADR-0047 "Ek: saklama"): an open
// flag whose target was deleted for good closes as target_gone; a closed
// flag goes a year after its decision; a flag of a held tayfa is left alone.
func TestExpireModerationFlags(t *testing.T) {
	e := setup(t)
	tf, admin := e.newTayfa(t)
	held, _ := e.newTayfa(t)
	e.hold(t, held, legalhold.TargetTayfa, held, legalhold.MaxDays)

	question := id.New()
	e.exec(t, `INSERT INTO questions (id, tayfa_id, author_id, title, client_request_id) VALUES ($1, $2, $3, 'Kamp yeri önerisi var mı?', $4)`,
		question.PG(), tf.PG(), admin.PG(), id.New().PG())

	goneVehicle := e.modFlag(t, moderation.TargetGarageVehicle, id.New(), id.ID{}, "open", time.Time{})
	liveQuestion := e.modFlag(t, moderation.TargetQuestion, question, tf, "open", time.Time{})
	heldGone := e.modFlag(t, moderation.TargetLibraryItem, id.New(), held, "open", time.Time{})
	tayfaFlag := e.modFlag(t, moderation.TargetTayfa, tf, tf, "open", time.Time{})
	old := e.modFlag(t, moderation.TargetAnswer, id.New(), tf, "cleared", e.base.Add(-moderation.FlagRetention-day))
	recent := e.modFlag(t, moderation.TargetDailyItem, id.New(), tf, "actioned", e.base.Add(-30*day))
	heldOld := e.modFlag(t, moderation.TargetMaterial, id.New(), held, "cleared", e.base.Add(-moderation.FlagRetention-day))

	// goneVehicle closes, old goes.
	run(t, "kelime işareti", e.at(t, 0).ExpireModerationFlags, 2)
	for f, want := range map[id.ID]string{
		goneVehicle: moderation.FlagTargetGone, liveQuestion: "open", heldGone: "open", tayfaFlag: "open",
		old: "yok", recent: "actioned", heldOld: "cleared",
	} {
		if got := e.modStatus(t, f); got != want {
			t.Errorf("işaret %s: durum %s, beklenen %s", f, got, want)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM moderation_flags WHERE id = $1 AND decided_at = $2`, goneVehicle.PG(), e.base); n != 1 {
		t.Error("kendiliğinden kapanan işaretin karar zamanı yazılmadı")
	}

	// A year later the target_gone and actioned flags go too; the held
	// tayfa's flags stay while the hold lasts.
	run(t, "kelime işareti, bir yıl sonra", e.at(t, moderation.FlagRetention+day).ExpireModerationFlags, 2)
	for f, want := range map[id.ID]string{goneVehicle: "yok", recent: "yok", heldGone: "open", heldOld: "cleared", liveQuestion: "open"} {
		if got := e.modStatus(t, f); got != want {
			t.Errorf("bir yıl sonra işaret %s: durum %s, beklenen %s", f, got, want)
		}
	}
}

// TestExpireModerationFlagsPollTag (T-59): a poll's and a tag's open flag
// stays while its row does (a deleted, not yet purged poll included) and
// closes as target_gone once the row is gone.
func TestExpireModerationFlagsPollTag(t *testing.T) {
	e := setup(t)
	tf, _ := e.newTayfa(t)
	poll, tag := id.New(), id.New()
	e.exec(t, `WITH p AS (INSERT INTO polls (id, tayfa_id, question, created_at, deleted_at) VALUES ($1, $2, 'Hangi hafta?', $3, $3) RETURNING id)
		INSERT INTO poll_options (id, poll_id, text, position)
		SELECT gen_random_uuid(), p.id, o.text, o.position FROM p, (VALUES ('Bu hafta', 0), ('Gelecek hafta', 1)) AS o (text, position)`,
		poll.PG(), tf.PG(), e.base.Add(-day))
	e.exec(t, `INSERT INTO tags (id, tayfa_id, name, name_normalized) VALUES ($1, $2, 'Kamp', 'kamp')`, tag.PG(), tf.PG())

	livePoll := e.modFlag(t, moderation.TargetPoll, poll, tf, "open", time.Time{})
	liveTag := e.modFlag(t, moderation.TargetTag, tag, tf, "open", time.Time{})
	gonePoll := e.modFlag(t, moderation.TargetPoll, id.New(), tf, "open", time.Time{})
	goneTag := e.modFlag(t, moderation.TargetTag, id.New(), tf, "open", time.Time{})

	run(t, "kelime işareti", e.at(t, 0).ExpireModerationFlags, 2)
	for f, want := range map[id.ID]string{
		livePoll: "open", liveTag: "open", gonePoll: moderation.FlagTargetGone, goneTag: moderation.FlagTargetGone,
	} {
		if got := e.modStatus(t, f); got != want {
			t.Errorf("işaret %s: durum %s, beklenen %s", f, got, want)
		}
	}
}
