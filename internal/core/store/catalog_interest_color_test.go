package store

import (
	"context"
	"maps"
	"slices"
	"testing"

	coredb "github.com/murattarslan-dev/tayfam-api/db/core"
)

// 00077 (issue #405; ADR-0025 "Notlar 2026-12-07") gives every interest a
// key of the interest palette: the seed's fourteen interests and Genel
// each their own colour, the CHECK refuses anything else (a hex value
// too), core_app may change the colour, and Up and Down each raise the
// catalog version once.
func TestCatalogInterestColorMigration(t *testing.T) {
	pool, q := setup(t)
	admin := adminOf(t, pool)
	ctx := context.Background()
	up, down := migrationParts(t, coredb.Migrations(), "00077_catalog_interest_color.sql")
	exec := func(sql string) error {
		_, err := admin.Exec(ctx, sql)
		return err
	}
	version := func() int64 {
		t.Helper()
		v, err := q.GetCatalogVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	want := map[string]string{
		"automotive": "mango", "nature": "orman", "water": "deniz", "sports": "nar", "games": "mor",
		"travel": "turkuaz", "environment": "fistik", "animals": "tarcin", "books": "bordo", "arts": "fusya",
		"learning": "limon", "food": "mandalina", "faith": "civit", "education": "petrol", "general": "lavanta",
	}
	colors := func() map[string]string {
		t.Helper()
		rows, err := q.ListCatalogInterests(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[string]string, len(rows))
		for _, r := range rows {
			out[r.Key] = r.Color
		}
		return out
	}
	got := colors()
	if !maps.Equal(got, want) {
		t.Fatalf("renkler = %v, beklenen %v", got, want)
	}
	// Each interest has its own colour.
	vals := slices.Sorted(maps.Values(got))
	if len(slices.Compact(vals)) != len(want) {
		t.Fatalf("aynı rengi taşıyan ilgi alanları: %v", vals)
	}

	// The CHECK: only palette keys, never a hex value or an empty one.
	for _, bad := range []string{"#FF00FF", "pembe", "", "Mango"} {
		_, err := pool.Exec(ctx, `UPDATE catalog_interests SET color = $1 WHERE key = 'arts'`, bad)
		if constraintOf(err) != "catalog_interests_color" {
			t.Fatalf("%q kabul edildi: %v", bad, err)
		}
	}
	// core_app may change the colour (the panel), nothing else new.
	if _, err := pool.Exec(ctx, `UPDATE catalog_interests SET color = 'limon' WHERE key = 'arts'`); err != nil {
		t.Fatal(err)
	}
	// An insert without a colour (older migrations) gets Genel's.
	if err := exec(`INSERT INTO catalog_interests (key, position, labels, icon) VALUES ('dance', 990, '{"tr": "Dans", "en": "Dance"}', 'music_note')`); err != nil {
		t.Fatal(err)
	}
	if c := colors()["dance"]; c != "lavanta" {
		t.Fatalf("renksiz kayıt = %q", c)
	}

	// Down removes the column and raises the version; Up again maps the
	// seed and leaves an entry it does not know at Genel.
	before := version()
	if err := exec(down); err != nil {
		t.Fatal(err)
	}
	if version() != before+1 {
		t.Fatal("geri almada katalog sürümü artmadı")
	}
	if err := exec(up); err != nil {
		t.Fatal(err)
	}
	if version() != before+2 {
		t.Fatal("kurulumda katalog sürümü artmadı")
	}
	want["dance"] = "lavanta"
	if got := colors(); !maps.Equal(got, want) {
		t.Fatalf("yeniden kurunca renkler = %v", got)
	}
}
