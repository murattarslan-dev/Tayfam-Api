-- Kelime filtresi ikinci aşama (issue #372; ADR-0047 "Ek: ikinci aşama").
--
-- 00071'deki işaret yalnızca tayfa adı/açıklaması ve etkinlik
-- başlığı/açıklaması içindi (target_id = coalesce(event_id, tayfa_id)).
-- Bu aşamada core'daki diğer serbest metinler de terim listesinden geçer:
-- soru-cevap ve soru havuzu (soru, cevap), kütüphane kalemi, materyal,
-- garaj aracı, misafir takma adı, serbest oylama seçeneği, etkinlik
-- soruları, günlük, ana sayfa geri sayımı. Platform sahibinin 2026-12-01
-- kararı: eşleşme, sistemin o içeriği şikâyet etmesi gibi işler; panel
-- eşleşen içeriğin metnini görür.
--
--   target_type  İşaretin hedef türü. 'tayfa' ve 'event' 00071'deki iki
--                türdür (mevcut satırlar bunlara taşınır).
--   target_id    Hedefin kimliği. Artık üretilmiş kolon değildir: yeni
--                türlerde hedef kendi tablosundaki satırdır (soru, kalem,
--                araç…). Ana sayfa geri sayımının satır kimliği yoktur
--                (tayfa_home_widgets'in anahtarı tayfa + bileşendir);
--                hedefi tayfadır, türü ayırır.
--   tayfa_id     Artık boş olabilir: garaj aracı tayfaya değil kişiye
--                aittir. Diğer bütün türlerde zorunludur.
--   event_id     Etkinlik bileşenlerinde (misafir, oylama seçeneği,
--                etkinlik sorusu) etkinliktir; etkinlik kalıcı silinince
--                işaret de gider.
--
-- Hedef başına bir açık işaret kuralı (target_type, target_id) üzerinden
-- sürer. Yeni türlerin tablolarına foreign key yoktur (çok biçimli hedef);
-- tayfa ya da etkinlik kalıcı silinince işaret yine cascade ile gider.
-- Hedefi tek başına kalıcı silinen işaret (ör. hesabı silinen kişinin garaj
-- aracı) panelde "hedef yok" olarak görünür ve kapatılır.
--
-- Keşfet'e etkisi yoktur: discover_event_visible yalnızca 'tayfa' ve
-- 'event' türündeki açık işaretlere bakar. Ana sayfa geri sayımının hedefi
-- tayfanın kimliği olduğu için bu ayrım açıkça yazılır.
--
-- Kişi tutan kolon eklenmez; metnin kopyası tutulmaz.
--
-- Veri taşınır: mevcut işaretlere tür yazılır (event_id varsa 'event',
-- yoksa 'tayfa'). Veri silinmez.
--
-- Geri alma planı: Down yeni türlerdeki işaretleri siler (açık ya da
-- kapalı), target_id'yi yeniden üretilmiş kolon yapar ve fonksiyonu
-- 00071'deki haline döndürür. Uygulama kodu da birlikte geri alınmalıdır.

-- +goose Up

ALTER TABLE moderation_flags ALTER COLUMN target_id DROP EXPRESSION;
ALTER TABLE moderation_flags ADD COLUMN target_type text;
UPDATE moderation_flags SET target_type = CASE WHEN event_id IS NULL THEN 'tayfa' ELSE 'event' END;
ALTER TABLE moderation_flags
  ALTER COLUMN target_type SET NOT NULL,
  ALTER COLUMN target_id SET NOT NULL,
  ALTER COLUMN tayfa_id DROP NOT NULL;

ALTER TABLE moderation_flags
  ADD CONSTRAINT moderation_flags_target_type CHECK (target_type IN (
    'tayfa', 'event', 'question', 'answer', 'library_item', 'material', 'garage_vehicle',
    'event_guest', 'event_vote_option', 'event_question', 'daily_item', 'home_countdown')),
  ADD CONSTRAINT moderation_flags_target CHECK (CASE target_type
    WHEN 'tayfa' THEN tayfa_id IS NOT NULL AND event_id IS NULL AND target_id = tayfa_id
    WHEN 'home_countdown' THEN tayfa_id IS NOT NULL AND event_id IS NULL AND target_id = tayfa_id
    WHEN 'event' THEN tayfa_id IS NOT NULL AND target_id = event_id
    WHEN 'garage_vehicle' THEN tayfa_id IS NULL AND event_id IS NULL
    WHEN 'event_guest' THEN tayfa_id IS NOT NULL AND event_id IS NOT NULL
    WHEN 'event_vote_option' THEN tayfa_id IS NOT NULL AND event_id IS NOT NULL
    WHEN 'event_question' THEN tayfa_id IS NOT NULL AND event_id IS NOT NULL
    ELSE tayfa_id IS NOT NULL AND event_id IS NULL
  END);

DROP INDEX moderation_flags_open_target;
CREATE UNIQUE INDEX moderation_flags_open_target ON moderation_flags (target_type, target_id) WHERE status = 'open';
DROP INDEX moderation_flags_tayfa;
CREATE INDEX moderation_flags_tayfa ON moderation_flags (tayfa_id) WHERE tayfa_id IS NOT NULL;

-- Keşfet: yalnızca tayfanın ve etkinliğin kendi işareti. Gövde 00071'deki
-- tanımın aynısıdır, yalnızca son koşula tür eklenmiştir.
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
                      WHERE mf.status = 'open'
                        AND ((mf.target_type = 'event' AND mf.target_id = e.id)
                          OR (mf.target_type = 'tayfa' AND mf.target_id = e.tayfa_id)))
  )
$$;
-- +goose StatementEnd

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
      AND NOT EXISTS (SELECT 1 FROM moderation_flags mf
                      WHERE mf.status = 'open' AND mf.target_id IN (e.id, e.tayfa_id))
  )
$$;
-- +goose StatementEnd

DELETE FROM moderation_flags WHERE target_type NOT IN ('tayfa', 'event');
DROP INDEX moderation_flags_open_target;
DROP INDEX moderation_flags_tayfa;
ALTER TABLE moderation_flags
  DROP CONSTRAINT moderation_flags_target,
  DROP CONSTRAINT moderation_flags_target_type,
  DROP COLUMN target_type,
  DROP COLUMN target_id,
  ALTER COLUMN tayfa_id SET NOT NULL;
ALTER TABLE moderation_flags ADD COLUMN target_id uuid GENERATED ALWAYS AS (coalesce(event_id, tayfa_id)) STORED;
CREATE UNIQUE INDEX moderation_flags_open_target ON moderation_flags (target_id) WHERE status = 'open';
CREATE INDEX moderation_flags_tayfa ON moderation_flags (tayfa_id);
