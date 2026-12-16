-- Kelime filtresi: tayfa anketi seçenekleri ve Soru-Cevap etiketleri
-- (issue #416, T-59; ADR-0047 "Ek: anket seçenekleri ve Soru-Cevap
-- etiketleri").
--
-- İkinci aşama (00072) "anket seçeneği"ni yalnızca etkinliğin serbest
-- oylama seçeneği (event_vote_option) olarak uyguladı; iki yüzey kapsam
-- dışı kalmıştı. İkisi de aynı kuralla çalışır: yazıldıkları transaction'da
-- terim listesinden geçer, eşleşme yazmayı reddetmez, panel kuyruğuna düşer.
--
--   target_type 'poll'  Tayfa anketinin seçenekleri. Anket açıldıktan sonra
--                       değişmez; hedef anketin kendisidir (target_id =
--                       polls.id), bütün seçenekleri tek işarettir. Anketin
--                       etkinlik bağlantısı isteğe bağlıdır ve etkinlik
--                       kalıcı silinince boşalır; işaret etkinliği bağlam
--                       almaz (event_id NULL), tayfa zorunludur.
--   target_type 'tag'   Soru-Cevap'ın serbest etiketi (target_id =
--                       tags.id). Etiket yalnızca ilk yazıldığında (yeni
--                       oluşturulurken) kontrol edilir; adı değişmez.
--
-- Yeni türlerin tablolarına foreign key yoktur (00072'deki çok biçimli
-- hedef); tayfa kalıcı silinince işaret cascade ile gider. Hedefi tek
-- başına kalıcı silinen açık işareti (etiket silindiğinde hemen, anket
-- 30 gün sonra) günlük saklama işi 'target_gone' ile kapatır (00076).
--
-- moderation_flags_target CHECK'inin ELSE kolu (tayfa zorunlu, etkinlik
-- yok) iki türe de uyar; değişmez. Keşfet'e etkisi yoktur
-- (discover_event_visible yalnızca 'tayfa' ve 'event' türüne bakar).
--
-- Kişi tutan kolon ve metin kopyası eklenmez. Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down iki türdeki işaretleri siler (açık ya da kapalı)
-- ve CHECK'i 00072'deki haline döndürür. Uygulama kodu da birlikte geri
-- alınmalıdır.

-- +goose Up

ALTER TABLE moderation_flags
  DROP CONSTRAINT moderation_flags_target_type,
  ADD CONSTRAINT moderation_flags_target_type CHECK (target_type IN (
    'tayfa', 'event', 'question', 'answer', 'library_item', 'material', 'garage_vehicle',
    'event_guest', 'event_vote_option', 'event_question', 'daily_item', 'home_countdown',
    'poll', 'tag'));

-- +goose Down

DELETE FROM moderation_flags WHERE target_type IN ('poll', 'tag');
ALTER TABLE moderation_flags
  DROP CONSTRAINT moderation_flags_target_type,
  ADD CONSTRAINT moderation_flags_target_type CHECK (target_type IN (
    'tayfa', 'event', 'question', 'answer', 'library_item', 'material', 'garage_vehicle',
    'event_guest', 'event_vote_option', 'event_question', 'daily_item', 'home_countdown'));
