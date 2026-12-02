package event

import (
	"testing"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// TestTermCheck (issue #372, ADR-0047): an event's title and description
// meet the term list when written. A match never blocks; it opens one flag
// per event, and only the fields written are checked again.
func TestTermCheck(t *testing.T) {
	e := setup(t)
	tf, admin := e.newTayfa(t)
	if _, err := e.admin.Exec(ctx, `INSERT INTO moderation_terms (id, term, match, category) VALUES
	    ($1, 'portakal', 'word', 'other'), ($2, 'seker', 'contains', 'drugs')`, id.New().PG(), id.New().PG()); err != nil {
		t.Fatal(err)
	}
	flags := func(ev id.ID) (n int, cats string) {
		t.Helper()
		must(t, e.admin.QueryRow(ctx, `SELECT count(*), coalesce(max(array_to_string(categories, ',')), '')
		    FROM moderation_flags WHERE event_id = $1 AND status = 'open'`, ev.PG()).Scan(&n, &cats))
		return n, cats
	}

	clean := e.create(t, tf, admin, input())
	if n, _ := flags(clean.ID); n != 0 {
		t.Fatalf("temiz etkinlikte işaret: %d", n)
	}

	in := input()
	in.Title = "P0RTAKAL toplama"
	v := e.create(t, tf, admin, in)
	if n, cats := flags(v.ID); n != 1 || cats != "other" {
		t.Fatalf("başlık işareti: %d %q", n, cats)
	}

	// A new match adds its category to the same open flag.
	in.Description = "Şekerleme de var"
	if _, err := e.svc.Update(ctx, admin, tf, v.ID, []string{FieldDescription}, in); err != nil {
		t.Fatal(err)
	}
	if n, cats := flags(v.ID); n != 1 || cats != "drugs,other" {
		t.Fatalf("birleşen işaret: %d %q", n, cats)
	}

	// After the panel clears it, an edit of another field does not flag
	// the unchanged text again; writing the title does.
	if _, err := e.admin.Exec(ctx, `UPDATE moderation_flags SET status = 'cleared', decided_at = now() WHERE event_id = $1`, v.ID.PG()); err != nil {
		t.Fatal(err)
	}
	in.Capacity = 20
	if _, err := e.svc.Update(ctx, admin, tf, v.ID, []string{FieldCapacity}, in); err != nil {
		t.Fatal(err)
	}
	if n, _ := flags(v.ID); n != 0 {
		t.Fatalf("değişmeyen metin yeniden işaretlendi: %d", n)
	}
	if _, err := e.svc.Update(ctx, admin, tf, v.ID, []string{FieldTitle}, in); err != nil {
		t.Fatal(err)
	}
	if n, cats := flags(v.ID); n != 1 || cats != "other" {
		t.Fatalf("yeniden yazılan başlık: %d %q", n, cats)
	}
}
