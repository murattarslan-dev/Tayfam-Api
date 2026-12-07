package catalog

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The interest palette (ADR-0025 "Notlar 2026-12-07") is the same in
// three places: InterestColors, the CHECK of catalog_interests.color
// (00077) and the InterestColor enum of gateway.yaml. Every key has a
// Turkish and an English name for the panel, and Genel's colour is in it.
func TestInterestColors(t *testing.T) {
	cs := InterestColors()
	keys := make([]string, 0, len(cs))
	for _, c := range cs {
		if c.Labels["tr"] == "" || c.Labels["en"] == "" || !ValidColor(c.Key) {
			t.Fatalf("renk %+v", c)
		}
		keys = append(keys, c.Key)
	}
	if len(keys) != 15 || len(slices.Compact(slices.Sorted(slices.Values(keys)))) != 15 || !ValidColor(ColorGeneral) {
		t.Fatalf("palet = %v", keys)
	}
	for _, bad := range []string{"", "#FFB000", "Mango", "pembe"} {
		if ValidColor(bad) {
			t.Fatalf("%q geçerli sayıldı", bad)
		}
	}

	// The database accepts exactly these keys.
	_, app, _ := setup(t)
	for _, k := range keys {
		exec(t, app, `UPDATE catalog_interests SET color = $1 WHERE key = 'arts'`, k)
	}

	// gateway.yaml's enum lists the same keys in the same order.
	b, err := os.ReadFile("../../../../api/openapi/gateway.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)\n    InterestColor:\n.*?\n      enum: \[([^\]]*)\]`).FindSubmatch(b)
	if m == nil {
		t.Fatal("gateway.yaml'da InterestColor yok")
	}
	var enum []string
	for _, k := range strings.Split(string(m[1]), ",") {
		enum = append(enum, strings.TrimSpace(k))
	}
	if !slices.Equal(enum, keys) {
		t.Fatalf("gateway.yaml enum = %v, palet = %v", enum, keys)
	}
}

// A row whose colour is not a palette key fails the read like any other
// bad row ("assume breach"), instead of reaching a client.
func TestInterestsRefuseUnknownColor(t *testing.T) {
	svc, _, admin := setup(t)
	exec(t, admin, `ALTER TABLE catalog_interests DROP CONSTRAINT catalog_interests_color`)
	exec(t, admin, `UPDATE catalog_interests SET color = '#FF00FF' WHERE key = 'arts'`)
	if _, _, err := svc.Get(ctx, 0); err == nil {
		t.Fatal("geçersiz renkli katalog okundu")
	}
}
