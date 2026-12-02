-- Delil dondurma ve yetkili makama bildirim kaydı (issue #378; ADR-0012
-- "Delil dondurma", ADR-0049; proje dokümanı 06-moderasyon §5).
--
--   legal_holds         Bir içeriğin, tayfanın ya da şikâyet kaydının yasal
--                       bekletmesi. Bekletme açıkken (released_at NULL) hedef
--                       30 günlük kalıcı silmeden, hesap silmedeki kalıcı
--                       silmelerden ve dosya silme kuyruğundan, şikâyet kaydı
--                       1 yıllık saklama silmesinden muaftır. Kontrol tek
--                       yerdedir: legal_hold_blocks().
--                         target_type/target_id  dondurulan şey. 'report':
--                                    şikâyet kaydının kendisi (birebir ve
--                                    kanal mesajı, kullanıcı şikâyetleri:
--                                    delil şikâyetin içindedir).
--                         tayfa_id   hedefin tayfası (garaj aracında ve
--                                    birebir mesaj şikâyetinde yok). Açık
--                                    bekletme tayfanın kalıcı silinmesini
--                                    durdurur: tayfa silinince içerik de
--                                    cascade ile giderdi.
--                         parent_id  kalıcı silinince hedefi cascade ile
--                                    götürecek üst kayıt: cevabın sorusu,
--                                    günlük kaydının, albüm fotoğrafının ve
--                                    etkinlik sorusunun etkinliği.
--                         report_id  bekletmenin şikâyeti; açıkken şikâyet
--                                    kaydı silinmez.
--                       Hedef başına bir açık bekletme vardır. Kişi tutan kolon
--                       yoktur: koyan, uzatan ve kaldıran platform yöneticisi
--                       ve yazılı gerekçe platform denetim kaydındadır
--                       (identity). Kendiliğinden konan bekletme (şikâyet
--                       gerekçesi child_safety ya da violence) source =
--                       'report'tır. Süre dolunca günlük iş kaldırır
--                       (release_kind = 'expired'); biten bekletme 1 yıl sonra
--                       silinir.
--   legal_hold_notices  Yetkili makama yapılan bildirim, makamdan gelen resmi
--                       talep ve talebe yapılan teslim kayıtları (kurum, tarih,
--                       başvuru/dosya numarası). Kişi adı ya da içerik
--                       tutmaz. Bekletme silinince gider.
--
-- Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down iki tabloyu ve fonksiyonu siler; açık bekletmeler
-- ve bildirim kayıtları kaybolur, kalıcı silme bekletmedeki içeriği bir
-- sonraki turda siler. Uygulama kodu (sorgular legal_hold_blocks'u çağırır)
-- da birlikte geri alınmalıdır.

-- +goose Up

CREATE TABLE legal_holds (
  id           uuid PRIMARY KEY,
  target_type  text NOT NULL,
  target_id    uuid NOT NULL,
  tayfa_id     uuid REFERENCES tayfas (id) ON DELETE SET NULL,
  parent_id    uuid,
  report_id    uuid REFERENCES reports (id) ON DELETE SET NULL,
  category     text NOT NULL,
  source       text NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  released_at  timestamptz,
  release_kind text,

  CONSTRAINT legal_holds_target_type CHECK (target_type IN (
    'tayfa', 'report', 'announcement', 'event', 'question', 'answer', 'poll',
    'log_entry', 'event_photo', 'event_question', 'daily_item', 'library_item',
    'material', 'garage_vehicle')),
  -- Tayfa ve şikâyet satırı bekletme bittikten sonra silinebilir (SET NULL).
  CONSTRAINT legal_holds_tayfa_target CHECK (target_type <> 'tayfa' OR tayfa_id IS NULL OR target_id = tayfa_id),
  CONSTRAINT legal_holds_report_target CHECK (target_type <> 'report' OR report_id IS NULL OR target_id = report_id),
  CONSTRAINT legal_holds_category CHECK (category IN (
    'child_safety', 'violence', 'crime', 'authority_request', 'other')),
  CONSTRAINT legal_holds_source CHECK (source IN ('report', 'panel')),
  CONSTRAINT legal_holds_expires CHECK (expires_at > created_at),
  CONSTRAINT legal_holds_release_kind CHECK (release_kind IS NULL OR release_kind IN ('panel', 'expired')),
  CONSTRAINT legal_holds_released CHECK ((released_at IS NULL) = (release_kind IS NULL))
);

-- Hedef başına bir açık bekletme; UUIDv7 kimlikleri türler arasında
-- çakışmaz.
CREATE UNIQUE INDEX legal_holds_active_target ON legal_holds (target_id) WHERE released_at IS NULL;
CREATE INDEX legal_holds_active_tayfa ON legal_holds (tayfa_id) WHERE released_at IS NULL AND tayfa_id IS NOT NULL;
CREATE INDEX legal_holds_active_parent ON legal_holds (parent_id) WHERE released_at IS NULL AND parent_id IS NOT NULL;
CREATE INDEX legal_holds_active_report ON legal_holds (report_id) WHERE released_at IS NULL AND report_id IS NOT NULL;
-- Süre dolumu ve panel listesi.
CREATE INDEX legal_holds_active_expiry ON legal_holds (expires_at) WHERE released_at IS NULL;
-- Biten bekletmelerin silinmesi.
CREATE INDEX legal_holds_ended ON legal_holds (released_at) WHERE released_at IS NOT NULL;
-- Foreign key'lerin SET NULL'u için.
CREATE INDEX legal_holds_tayfa ON legal_holds (tayfa_id) WHERE tayfa_id IS NOT NULL;
CREATE INDEX legal_holds_report ON legal_holds (report_id) WHERE report_id IS NOT NULL;

CREATE TABLE legal_hold_notices (
  id          uuid PRIMARY KEY,
  hold_id     uuid NOT NULL REFERENCES legal_holds (id) ON DELETE CASCADE,
  -- 'report': platform makama bildirdi; 'request': makamdan resmi talep
  -- geldi; 'delivery': talep edilen veri teslim edildi.
  kind        text NOT NULL,
  authority   text NOT NULL,
  occurred_on date NOT NULL,
  -- Başvuru, ihbar ya da dosya numarası. Kişi adı yazılmaz.
  reference   text,
  created_at  timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT legal_hold_notices_kind CHECK (kind IN ('report', 'request', 'delivery')),
  CONSTRAINT legal_hold_notices_authority CHECK (authority IN (
    'emergency', 'btk', 'prosecutor', 'police', 'gendarmerie', 'court', 'other')),
  CONSTRAINT legal_hold_notices_reference CHECK (
    reference IS NULL OR (char_length(reference) BETWEEN 1 AND 100 AND reference !~ '[[:cntrl:]]'))
);
CREATE INDEX legal_hold_notices_hold ON legal_hold_notices (hold_id, occurred_on, created_at);

-- Bekletme kontrolü. x: silinecek satırın kimliği (içerik, etkinlik, soru,
-- tayfa, şikâyet ya da bir dosyanın bağlı olduğu satır); tayfa: satırın
-- tayfası (yoksa NULL). Satır bir açık bekletmenin hedefi, tayfası, üst
-- kaydı ya da şikâyetiyse ya da satırın tayfası bütünüyle dondurulmuşsa
-- true döner.
-- +goose StatementBegin
CREATE FUNCTION legal_hold_blocks(x uuid, tayfa uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT 1 FROM legal_holds h
    WHERE h.released_at IS NULL
      AND (h.target_id = x OR h.tayfa_id = x OR h.parent_id = x OR h.report_id = x
           OR (h.target_type = 'tayfa' AND h.target_id = tayfa))
  )
$$;
-- +goose StatementEnd

-- core_app (ADR-0015; varsayılan yetki SELECT ve INSERT'tir, 00016):
-- bekletmenin hedefi ve açılışı değişmez; yalnızca süresi uzatılır ve
-- kaldırılır. Biten bekletme saklama süresi dolunca silinir (bildirim
-- kayıtları cascade ile). Bildirim kaydı değiştirilmez.
GRANT UPDATE (expires_at, released_at, release_kind) ON legal_holds TO core_app;
GRANT DELETE ON legal_holds TO core_app;

-- +goose Down

DROP FUNCTION legal_hold_blocks(uuid, uuid);
DROP TABLE legal_hold_notices;
DROP TABLE legal_holds;
