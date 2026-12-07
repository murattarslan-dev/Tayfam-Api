-- İlgi alanı rengi (issue #405; ADR-0025 "Notlar 2026-12-07"; Tayfam-App
-- ADR-0038). Platform sahibi kararı: sohbet 2026-12-07 14:28.
--
-- Her ilgi alanının ayrı bir rengi olur; bir etkinliğin rengi türünün ana
-- ilgi alanının (interest_keys[1]) rengidir. Katalog hex taşımaz: ilgi alanı
-- istemcide tanımlı sabit paletten bir **renk anahtarı** taşır. Paletin açık
-- ve koyu tema tonları, üzerindeki metin rengi ve kontrastları istemcidedir
-- (Tayfam-App `core/tema/tayfam_ilgi_renkleri.dart`); sunucu yalnızca
-- anahtarı bilir. Bilinmeyen anahtarı istemci Genel rengine (lavanta)
-- düşürür.
--
--   catalog_interests.color   palet anahtarı; CHECK izinli 15 anahtar.
--                             Varsayılanı 'lavanta' (Genel): eski
--                             migration'ların ve testlerin renksiz INSERT'i
--                             geçerli bir anahtar alır. Panel her kayıtta
--                             rengi açıkça ister (Go'da zorunlu).
--
-- Eşleme (14 ilgi alanı + Genel):
--   automotive mango · nature orman · water deniz · sports nar · games mor ·
--   travel turkuaz · environment fistik · animals tarcin · books bordo ·
--   arts fusya · learning limon · food mandalina · faith civit ·
--   education petrol · general lavanta
-- Seed'den sonra panelden eklenmiş bir ilgi alanı varsayılanı (lavanta)
-- alır; platform sahibi panelden değiştirir.
--
-- core_app (ADR-0015) yalnızca color sütununda UPDATE alır (INSERT 00067'de
-- zaten tablonun bütünündedir).
--
-- Katalog bir kez değiştiği için catalog_meta.catalog_version bir artar;
-- istemciler ETag değiştiği için kataloğu yeniden çeker, catalog.changed'i
-- catalog-publish işi yayınlar (ADR-0042 §5). Olayın yükünde renk yoktur;
-- eşlenik identity migration'ı gerekmez (ADR-0042 §6).
--
-- Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down yetkiyi geri alır, sütunu (ve CHECK'ini) kaldırır,
-- catalog_version yine bir artar. Uygulama kodu da birlikte geri
-- alınmalıdır (yeni kod sütunu okur ve yazar).

-- +goose Up

ALTER TABLE catalog_interests
  ADD COLUMN color text NOT NULL DEFAULT 'lavanta',
  ADD CONSTRAINT catalog_interests_color CHECK (color IN (
    'mango', 'orman', 'deniz', 'nar', 'mor', 'turkuaz', 'fistik', 'tarcin',
    'bordo', 'fusya', 'limon', 'mandalina', 'civit', 'petrol', 'lavanta'));

UPDATE catalog_interests AS i SET color = m.color
FROM (VALUES
  ('automotive', 'mango'),
  ('nature', 'orman'),
  ('water', 'deniz'),
  ('sports', 'nar'),
  ('games', 'mor'),
  ('travel', 'turkuaz'),
  ('environment', 'fistik'),
  ('animals', 'tarcin'),
  ('books', 'bordo'),
  ('arts', 'fusya'),
  ('learning', 'limon'),
  ('food', 'mandalina'),
  ('faith', 'civit'),
  ('education', 'petrol'),
  ('general', 'lavanta')
) AS m (key, color)
WHERE i.key = m.key;

GRANT UPDATE (color) ON catalog_interests TO core_app;

UPDATE catalog_meta SET catalog_version = catalog_version + 1;

-- +goose Down

REVOKE UPDATE (color) ON catalog_interests FROM core_app;
ALTER TABLE catalog_interests DROP COLUMN color;
UPDATE catalog_meta SET catalog_version = catalog_version + 1;
