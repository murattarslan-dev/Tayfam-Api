-- Kelime filtresi işaretlerinin temizliği (issue #395; ADR-0047 "Ek:
-- saklama ve hedefi kalıcı silinen işaret").
--
--   status 'target_gone'  Hedefi kalıcı silinmiş açık işaret günlük saklama
--                         işinde kendiliğinden bu durumla kapanır (ikinci
--                         aşamanın türleri; tayfa ve etkinlik işareti zaten
--                         cascade ile gider). 'cleared' (sorun yok) panelin
--                         kararıdır; kimse içeriğe bakmadan kapanan işaret
--                         onunla karışmasın diye ayrı durumdur. Kapalı
--                         sayılır: Keşfet ve tekil açık işaret kuralı yalnızca
--                         'open'a bakar.
--   saklama               Kapanmış işaret ('cleared', 'actioned',
--                         'target_gone') kararından bir yıl sonra silinir
--                         (behavior_flags ile aynı süre, ADR-0048). Yasal
--                         bekletmesi olan hedefin (legal_hold_blocks,
--                         ADR-0049) işareti silinmez ve kendiliğinden
--                         kapanmaz.
--
-- core_app (ADR-0015) işarette DELETE alır: yalnızca saklama işi siler.
-- Kapanmış işaretler için karar zamanına kısmi indeks eklenir.
--
-- Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down 'target_gone' işaretlerini 'cleared' yapar (karar
-- zamanı kalır), CHECK'i, yetkiyi ve indeksi eski haline döndürür.
-- Uygulama kodu da birlikte geri alınmalıdır.

-- +goose Up

ALTER TABLE moderation_flags
  DROP CONSTRAINT moderation_flags_status,
  ADD CONSTRAINT moderation_flags_status CHECK (status IN ('open', 'cleared', 'actioned', 'target_gone'));

CREATE INDEX moderation_flags_decided_at ON moderation_flags (decided_at) WHERE status <> 'open';

GRANT DELETE ON moderation_flags TO core_app;

-- +goose Down

REVOKE DELETE ON moderation_flags FROM core_app;
DROP INDEX moderation_flags_decided_at;
UPDATE moderation_flags SET status = 'cleared' WHERE status = 'target_gone';
ALTER TABLE moderation_flags
  DROP CONSTRAINT moderation_flags_status,
  ADD CONSTRAINT moderation_flags_status CHECK (status IN ('open', 'cleared', 'actioned'));
