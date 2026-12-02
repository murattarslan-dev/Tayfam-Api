package store

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	coredb "github.com/murattarslan-dev/tayfam-api/db/core"
)

// labelMaps walks every catalog table and the type definitions (nested:
// fields, components, log fields, option labels) and yields every labels
// map with where it is.
const labelMaps = `WITH RECURSIVE n (src, j, under) AS (
  SELECT 'interest:' || key, labels, 'labels' FROM catalog_interests
  UNION ALL SELECT 'type:' || key, labels, 'labels' FROM catalog_event_types
  UNION ALL SELECT 'type:' || key, definition, '' FROM catalog_event_types
  UNION ALL SELECT 'version:' || type_key || '@' || version, labels, 'labels' FROM catalog_event_type_versions
  UNION ALL SELECT 'version:' || type_key || '@' || version, definition, '' FROM catalog_event_type_versions
  UNION ALL SELECT 'badge:' || key, labels, 'labels' FROM catalog_badges
  UNION ALL SELECT 'study:' || key, labels, 'labels' FROM catalog_study_tags
  UNION ALL SELECT 'preset:' || key, labels, 'labels' FROM catalog_score_presets
  UNION ALL
  SELECT n.src, c.v,
         CASE WHEN c.k = 'labels' OR n.under = 'option_labels' THEN 'labels'
              WHEN c.k = 'option_labels' THEN 'option_labels' ELSE '' END
  FROM n, LATERAL (
    SELECT k, v FROM jsonb_each(CASE WHEN jsonb_typeof(n.j) = 'object' AND n.under <> 'labels' THEN n.j ELSE '{}' END) AS e (k, v)
    UNION ALL
    SELECT '', v FROM jsonb_array_elements(CASE WHEN jsonb_typeof(n.j) = 'array' THEN n.j ELSE '[]' END) AS a (v)
  ) AS c
)
SELECT src, j FROM n WHERE under = 'labels'`

// withoutEnglishLabels takes the catalog back to where 00074 left it
// (00075's Down), for the tests of older catalog migrations: their Ups
// write Turkish-only labels, which 00075's CHECKs refuse (ADR-0050).
func withoutEnglishLabels(t *testing.T, admin *pgxpool.Pool) {
	t.Helper()
	_, down := migrationParts(t, coredb.Migrations(), "00075_catalog_labels_en.sql")
	if _, err := admin.Exec(context.Background(), down); err != nil {
		t.Fatal(err)
	}
}

// 00075 (issue #387, ADR-0050) gives every label of the catalog a
// non-empty English text, the nested ones of every type version included;
// it changes nothing else, raises the catalog version once, and its Down
// takes exactly the English texts it added away.
func TestCatalogLabelsEnMigration(t *testing.T) {
	pool, _ := setup(t)
	admin := adminOf(t, pool)
	ctx := context.Background()
	up, down := migrationParts(t, coredb.Migrations(), "00075_catalog_labels_en.sql")
	exec := func(sql string) error {
		_, err := admin.Exec(ctx, sql)
		return err
	}
	scalar := func(sql string) string {
		t.Helper()
		var s string
		if err := admin.QueryRow(ctx, sql).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	version := func() string {
		t.Helper()
		return scalar(`SELECT catalog_version::text FROM catalog_meta`)
	}
	// snapshot is every catalog row, the English texts removed: what 00075
	// must leave as it was.
	snapshot := func() string {
		t.Helper()
		return scalar(`SELECT concat_ws(' | ',
			(SELECT string_agg(concat_ws(',', key, position, (labels - 'en')::text, icon, status, default_widgets::text), ';' ORDER BY key) FROM catalog_interests),
			(SELECT string_agg(concat_ws(',', key, interest_keys::text, position, (labels - 'en')::text, icon, modes::text, status, version, catalog_drop_en_test(definition)::text), ';' ORDER BY key) FROM catalog_event_types),
			(SELECT string_agg(concat_ws(',', type_key, version, (labels - 'en')::text, icon, modes::text, catalog_drop_en_test(definition)::text), ';' ORDER BY type_key, version) FROM catalog_event_type_versions),
			(SELECT string_agg(concat_ws(',', key, parent_key, position, (labels - 'en')::text, status), ';' ORDER BY key) FROM catalog_study_tags),
			(SELECT string_agg(concat_ws(',', key, scope, position, (labels - 'en')::text, icon, rule::text, status), ';' ORDER BY key) FROM catalog_badges),
			(SELECT string_agg(concat_ws(',', key, position, labels::text, params::text, status), ';' ORDER BY key) FROM catalog_score_presets))`)
	}
	// The test's own copy of "remove every nested en": independent of the
	// migration's functions, which Up drops.
	if err := exec(`CREATE FUNCTION catalog_drop_en_test(j jsonb) RETURNS jsonb LANGUAGE plpgsql IMMUTABLE AS $$
		BEGIN
		  IF jsonb_typeof(j) = 'array' THEN
		    RETURN (SELECT COALESCE(jsonb_agg(catalog_drop_en_test(v) ORDER BY i), '[]') FROM jsonb_array_elements(j) WITH ORDINALITY AS a (v, i));
		  ELSIF jsonb_typeof(j) = 'object' THEN
		    RETURN (SELECT COALESCE(jsonb_object_agg(k, catalog_drop_en_test(v)) FILTER (WHERE NOT (k = 'en' AND jsonb_typeof(v) = 'string')), '{}')
		            FROM jsonb_each(j) AS e (k, v));
		  END IF;
		  RETURN j;
		END $$`); err != nil {
		t.Fatal(err)
	}

	// missing lists the labels maps without a non-empty English (or
	// Turkish) text.
	missing := func() []string {
		t.Helper()
		rows, err := admin.Query(ctx, `SELECT src || ' ' || j::text FROM (`+labelMaps+`) AS l
			WHERE NOT COALESCE(jsonb_typeof(j -> 'tr') = 'string' AND jsonb_typeof(j -> 'en') = 'string' AND j ->> 'en' <> '', false)`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// After the migrations: every label has English. The walk really
	// reaches the nested labels (the seed has ~870 maps).
	if m := missing(); len(m) != 0 {
		t.Fatalf("İngilizcesi olmayan %d etiket, ilki: %s", len(m), m[0])
	}
	var maps int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM (`+labelMaps+`) AS l`).Scan(&maps); err != nil || maps < 800 {
		t.Fatalf("taranan etiket sayısı = %d: %v", maps, err)
	}
	// Every label is translated but for the words that are the same in
	// English (names, brands, exams); a Turkish text left as its English
	// would show here.
	same := scalar(`SELECT string_agg(DISTINCT j ->> 'tr', '|' ORDER BY j ->> 'tr') FROM (` + labelMaps + `) AS l WHERE j ->> 'en' = j ->> 'tr'`)
	const wantSame = "101 Okey|Adventures|Badminton|Batak|Blitz|Bouldering|Chores|Cloze test|Dialogue|Festival|Flash|Friendship|" +
		"Grammar|Hackathon|In the kitchen|Natural forces|Okey|On the phone|Onsight|Padel|Paragraph completion|PC|Platform|" +
		"PlayStation|Rapid|Reading|Redpoint|Science|Sentence completion|Servet-i Fünun|Squash|Switch|Tanzimat|Teen life|" +
		"The Internet|Tourism|Translation|Vocabulary|Xbox|YKS — AYT|YKS — TYT|Yoga"
	if same != wantSame {
		t.Fatalf("çevrilmeden kalan etiketler = %s", same)
	}
	// The context overrides (ADR-0050 §2).
	for sql, want := range map[string]string{
		`SELECT labels ->> 'en' FROM catalog_interests WHERE key = 'sports'`:                                              "Sports",
		`SELECT definition #>> '{fields,1,option_labels,sport,en}' FROM catalog_event_types WHERE key = 'climbing'`:       "Sport",
		`SELECT definition #>> '{fields,0,labels,en}' FROM catalog_event_types WHERE key = 'running'`:                     "Type",
		`SELECT definition #>> '{components,1,params,fields,0,labels,en}' FROM catalog_event_types WHERE key = 'fishing'`: "Species",
		`SELECT labels ->> 'en' FROM catalog_event_types WHERE key = 'hike'`:                                              "Hiking",
		`SELECT labels ->> 'en' FROM catalog_study_tags WHERE key = 'tyt'`:                                                "YKS — TYT",
		`SELECT labels ->> 'en' FROM catalog_study_tags WHERE key = 'tyt_math_other'`:                                     "Other",
		`SELECT labels ->> 'en' FROM catalog_badges WHERE key = 'first_attendance'`:                                       "First event",
	} {
		if got := scalar(sql); got != want {
			t.Errorf("%s = %q, beklenen %q", sql, got, want)
		}
	}
	// No new type version: the current row is still its version row.
	if got := scalar(`SELECT count(*)::text FROM catalog_event_types AS t
		JOIN catalog_event_type_versions AS v ON v.type_key = t.key AND v.version = t.version
		WHERE t.definition = v.definition AND t.labels = v.labels`); got != scalar(`SELECT count(*)::text FROM catalog_event_types`) {
		t.Fatalf("güncel satırı sürüm satırıyla aynı türler = %s", got)
	}

	// Down takes exactly the English away (the presets keep theirs, as
	// before 00075) and raises the version.
	migrated, before := snapshot(), version()
	if err := exec(down); err != nil {
		t.Fatal(err)
	}
	if snapshot() != migrated {
		t.Fatal("geri alma İngilizce dışında bir şey değiştirdi")
	}
	if got := scalar(`SELECT count(*)::text FROM (` + labelMaps + `) AS l WHERE j ? 'en' AND src NOT LIKE 'preset:%'`); got != "0" {
		t.Fatalf("geri almadan sonra İngilizceli etiket = %s", got)
	}
	if version() == before {
		t.Fatal("geri almada katalog sürümü artmadı")
	}
	// Without the CHECKs a Turkish-only label is accepted again.
	if err := exec(`UPDATE catalog_interests SET labels = '{"tr": "Doğa"}' WHERE key = 'nature'`); err != nil {
		t.Fatal(err)
	}

	// Up again: the same result; text without a translation (an entry the
	// panel added after the seed) gets its Turkish text, an existing
	// English stays.
	if err := exec(`INSERT INTO catalog_interests (key, position, labels, icon) VALUES ('dance', 990, '{"tr": "Dans"}', 'music_note');
		UPDATE catalog_badges SET labels = '{"tr": "Şampiyon", "en": "Winner"}' WHERE key = 'championship'`); err != nil {
		t.Fatal(err)
	}
	before = version()
	if err := exec(up); err != nil {
		t.Fatal(err)
	}
	if m := missing(); len(m) != 0 {
		t.Fatalf("yeniden kurunca İngilizcesi olmayan %d etiket, ilki: %s", len(m), m[0])
	}
	if got := scalar(`SELECT labels::text FROM catalog_interests WHERE key = 'dance'`); got != `{"en": "Dans", "tr": "Dans"}` {
		t.Fatalf("sözlükte olmayan = %s", got)
	}
	if got := scalar(`SELECT labels ->> 'en' FROM catalog_badges WHERE key = 'championship'`); got != "Winner" {
		t.Fatalf("var olan İngilizce = %s", got)
	}
	if version() == before {
		t.Fatal("katalog sürümü artmadı")
	}
	// The helper functions are gone.
	if got := scalar(`SELECT count(*)::text FROM pg_proc
		WHERE proname IN ('catalog_en_dict', 'catalog_en_overrides', 'catalog_label_en', 'catalog_definition_en', 'catalog_definition_drop_en')`); got != "0" {
		t.Fatalf("yardımcı fonksiyon kaldı: %s", got)
	}
	// Up is idempotent but for the version.
	raw := func() string {
		t.Helper()
		return scalar(`SELECT string_agg(src || j::text, ';' ORDER BY src, j::text) FROM (` + labelMaps + `) AS l`)
	}
	again := raw()
	if err := exec(up); err != nil {
		t.Fatal(err)
	}
	if raw() != again || strings.Contains(again, `"en": ""`) {
		t.Fatal("yeniden çalışınca katalog değişti")
	}
}
