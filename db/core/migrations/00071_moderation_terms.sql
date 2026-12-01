-- Meta veri kelime filtresi (issue #372; ADR-0012 "Kötüye kullanım tespiti",
-- ADR-0033 §4, ADR-0047; proje dokümanı 06-moderasyon §2).
--
--   moderation_terms  Kötüye kullanım terimleri. Yalnızca platform panelinden
--                     eklenir ve silinir; içeriği repoda, log'da ve denetim
--                     kaydında yoktur (filtreyi atlatma rehberi olmasın).
--                     `term` normalleştirilmiş biçimdir (moderation.Normalize):
--                     a–z ve rakam, kelimeler tek boşlukla. `match`:
--                     'word' = metinde ayrı kelime (ya da kelime dizisi)
--                     olarak geçer; 'contains' = kelimenin parçası olarak da
--                     geçer. Regex yoktur (platform sahibinin 2026-12-01
--                     kararı).
--   moderation_flags  Bir tayfanın adı/açıklaması ya da bir etkinliğin
--                     başlığı/açıklaması bir terime takıldığında açılan
--                     inceleme kaydı. Metnin kopyası tutulmaz: panel
--                     hedefin güncel metnini gösterir. Hedef başına en
--                     fazla bir açık işaret vardır (target_id = etkinlik ya
--                     da tayfa); yeni eşleşme açık işaretin kategorilerine
--                     eklenir. Panel işareti 'cleared' (sorun yok) ya da
--                     'actioned' (işlem yapıldı) ile kapatır. Tayfa ya da
--                     etkinlik kalıcı silinince işaretler de gider.
--
-- Eşleşme yayını engellemez (ADR-0012). Tek istisna Keşfet'tir: açık
-- işareti olan etkinlik, ya da adı/açıklaması işaretli tayfanın etkinliği,
-- panelde incelenene kadar Keşfet'te görünmez (ADR-0033 §4). Bu yüzden
-- discover_event_visible (00029) bir koşul daha alır.
--
-- Kişi tutan kolon yoktur: ekleyen ve karar veren platform yöneticisi
-- platform denetim kaydındadır (identity, platform_audit_logs).
--
-- Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down fonksiyonu 00029'daki haline döndürür ve iki
-- tabloyu siler; terim listesi ve işaretler kaybolur (liste panelden yeniden
-- girilmelidir). Uygulama kodu da birlikte geri alınmalıdır.

-- +goose Up

CREATE TABLE moderation_terms (
  id         uuid PRIMARY KEY,
  term       text NOT NULL,
  match      text NOT NULL,
  category   text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT moderation_terms_term CHECK (
    char_length(term) BETWEEN 2 AND 64 AND term ~ '^[a-z0-9]+( [a-z0-9]+)*$'),
  CONSTRAINT moderation_terms_match CHECK (match IN ('word', 'contains')),
  CONSTRAINT moderation_terms_category CHECK (
    category IN ('gambling', 'drugs', 'sexual', 'weapons', 'other')),
  CONSTRAINT moderation_terms_unique UNIQUE (term, match)
);

CREATE TABLE moderation_flags (
  id         uuid PRIMARY KEY,
  tayfa_id   uuid NOT NULL REFERENCES tayfas (id) ON DELETE CASCADE,
  -- NULL: işaret tayfanın adı/açıklaması içindir.
  event_id   uuid REFERENCES events (id) ON DELETE CASCADE,
  target_id  uuid GENERATED ALWAYS AS (coalesce(event_id, tayfa_id)) STORED,
  categories text[] NOT NULL,
  status     text NOT NULL DEFAULT 'open',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  decided_at timestamptz,

  CONSTRAINT moderation_flags_categories CHECK (
    cardinality(categories) BETWEEN 1 AND 5
    AND categories <@ ARRAY['gambling', 'drugs', 'sexual', 'weapons', 'other']::text[]),
  CONSTRAINT moderation_flags_status CHECK (status IN ('open', 'cleared', 'actioned')),
  CONSTRAINT moderation_flags_decided CHECK ((status = 'open') = (decided_at IS NULL))
);

-- Hedef başına bir açık işaret; yeni eşleşme bu indeks üzerinden birleşir.
CREATE UNIQUE INDEX moderation_flags_open_target ON moderation_flags (target_id) WHERE status = 'open';
-- Panel kuyruğu: eskiden yeniye.
CREATE INDEX moderation_flags_open_queue ON moderation_flags (created_at, id) WHERE status = 'open';
-- Kalıcı silmede cascade için.
CREATE INDEX moderation_flags_tayfa ON moderation_flags (tayfa_id);
CREATE INDEX moderation_flags_event ON moderation_flags (event_id) WHERE event_id IS NOT NULL;

-- Keşfet: açık işareti olan etkinlik ya da tayfa incelenene kadar görünmez.
-- Gövde 00029'daki tanımın aynısıdır, yalnızca son koşul eklenmiştir.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION discover_event_visible(viewer uuid, ev uuid, at timestamptz) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT 1
    FROM events e
    WHERE e.id = ev
      AND e.discoverable AND e.mode = 'in_person' AND e.status = 'scheduled' AND e.deleted_at IS NULL
      AND e.ends_at > at AND e.starts_at < at + interval '30 days'
      AND NOT EXISTS (SELECT 1 FROM memberships vm WHERE vm.tayfa_id = e.tayfa_id AND vm.user_id = viewer)
      AND EXISTS (SELECT 1 FROM tayfa_modules tm
                  WHERE tm.tayfa_id = e.tayfa_id AND tm.module = 'events' AND tm.enabled)
      AND NOT EXISTS (SELECT 1 FROM user_blocks ub
                      JOIN memberships bm ON bm.user_id = ub.blocked_id
                      WHERE ub.blocker_id = viewer AND bm.tayfa_id = e.tayfa_id AND bm.status = 'active')
      AND NOT EXISTS (SELECT 1 FROM user_blocks ub
                      JOIN memberships bm ON bm.user_id = ub.blocker_id
                      WHERE ub.blocked_id = viewer AND bm.tayfa_id = e.tayfa_id AND bm.status = 'active')
      AND tayfa_discover_listable(e.tayfa_id)
      AND NOT EXISTS (SELECT 1 FROM moderation_flags mf
                      WHERE mf.status = 'open' AND mf.target_id IN (e.id, e.tayfa_id))
  )
$$;
-- +goose StatementEnd

-- core_app (ADR-0015; varsayılan yetki SELECT ve INSERT'tir, 00016): terim
-- listesi panelden eklenir ve silinir, değiştirilmez; işaretin hedefi ve
-- açılışı değişmez, yalnızca kategorileri, durumu ve zamanları yazılır.
GRANT DELETE ON moderation_terms TO core_app;
GRANT UPDATE (categories, status, updated_at, decided_at) ON moderation_flags TO core_app;

-- +goose Down

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION discover_event_visible(viewer uuid, ev uuid, at timestamptz) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT 1
    FROM events e
    WHERE e.id = ev
      AND e.discoverable AND e.mode = 'in_person' AND e.status = 'scheduled' AND e.deleted_at IS NULL
      AND e.ends_at > at AND e.starts_at < at + interval '30 days'
      AND NOT EXISTS (SELECT 1 FROM memberships vm WHERE vm.tayfa_id = e.tayfa_id AND vm.user_id = viewer)
      AND EXISTS (SELECT 1 FROM tayfa_modules tm
                  WHERE tm.tayfa_id = e.tayfa_id AND tm.module = 'events' AND tm.enabled)
      AND NOT EXISTS (SELECT 1 FROM user_blocks ub
                      JOIN memberships bm ON bm.user_id = ub.blocked_id
                      WHERE ub.blocker_id = viewer AND bm.tayfa_id = e.tayfa_id AND bm.status = 'active')
      AND NOT EXISTS (SELECT 1 FROM user_blocks ub
                      JOIN memberships bm ON bm.user_id = ub.blocker_id
                      WHERE ub.blocked_id = viewer AND bm.tayfa_id = e.tayfa_id AND bm.status = 'active')
      AND tayfa_discover_listable(e.tayfa_id)
  )
$$;
-- +goose StatementEnd

DROP TABLE moderation_flags;
DROP TABLE moderation_terms;
