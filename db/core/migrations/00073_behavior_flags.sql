-- Davranış sinyalleri (T-15; ADR-0012 "Kötüye kullanım tespiti", ADR-0048).
--
--   behavior_flags  Bir sayının eşiği aştığı tayfa ya da kişi için açılan
--                   inceleme kaydı. Sinyaller içerik okumadan, yalnızca
--                   sayılarla hesaplanır (proje dokümanı 06-moderasyon §3):
--                     reports      çoklu şikâyet (tayfa ya da kişi; şikâyet
--                                  eden farklı kişi sayısı)
--                     growth       yeni hesaplarla hızlı büyüme (tayfa;
--                                  pencerede katılanlar ve içlerinde yeni
--                                  hesap olanlar)
--                     departures   toplu çıkış ya da yönetici engeli (tayfa;
--                                  ayrılanlar ve yöneticiyi engelleyenler)
--                     dm_requests  yabancılara toplu mesaj isteği (kişi;
--                                  günlük istek sınırına ulaşılan gün
--                                  sayısı; sayımı chat yapar, olayla gelir)
--                   Eşikler yapılandırmadadır (ADR-0048). Hedef başına
--                   en fazla bir açık işaret vardır; yeni sinyal açık
--                   işarete eklenir, sayılar en yüksek görülen değer olarak
--                   kalır. Panel işareti 'cleared' (sorun yok) ya da
--                   'actioned' (işlem yapıldı) ile kapatır; kapanıştan önce
--                   olan şeyler o hedef için bir daha sayılmaz.
--
-- moderation_flags (00071, kelime filtresi) ayrı kalır: hedefi metindir ve
-- kategorisi terim kategorisidir (ADR-0048).
--
-- Keşfet (platform sahibinin 2026-12-01 kararı): tayfa hedefli açık davranış
-- işareti, kelime filtresi gibi, panel işareti kapatana kadar tayfanın
-- etkinliklerini Keşfet'ten gizler; discover_event_visible bir koşul daha
-- alır. Tayfa içi etkilenmez. Kişi hedefli işaret Keşfet'i etkilemez.
--
-- Kişi tutan kolon yalnızca kişi hedefli işaretin target_id'sidir (identity
-- kimliği; veritabanları arası foreign key yoktur, ADR-0002). Hesap
-- silinince o kişinin işaretleri silinir (user.deleted). Tayfa kalıcı
-- silinince tayfanın işaretleri de gider (cascade). Kapanmış işaretler
-- kararından bir yıl sonra arka plan işiyle silinir. Karar veren platform
-- yöneticisi platform denetim kaydındadır (identity).
--
-- Sinyal sorguları için dört kısmi indeks eklenir (şikâyet, katılım,
-- ayrılma ve engelleme zamanı). Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down discover_event_visible'ı 00072'deki haline döndürür,
-- tabloyu ve indeksleri siler; açık ve kapanmış
-- davranış işaretleri kaybolur (bir sonraki günlük çalışma eşiği aşan
-- hedefleri yeniden işaretler). Uygulama kodu da birlikte geri alınmalıdır.

-- +goose Up

CREATE TABLE behavior_flags (
  id                uuid PRIMARY KEY,
  target_type       text NOT NULL,
  target_id         uuid NOT NULL,
  -- Tayfa hedefli işarette tayfa (= target_id); kişi hedefli işarette NULL.
  tayfa_id          uuid REFERENCES tayfas (id) ON DELETE CASCADE,
  signals           text[] NOT NULL,
  -- Açık işaretin bir pencerede görülen en yüksek sayıları; sinyali
  -- olmayan sayı NULL'dır.
  reporters         integer,
  joins             integer,
  new_account_joins integer,
  departures        integer,
  admin_blockers    integer,
  dm_limit_days     integer,
  status            text NOT NULL DEFAULT 'open',
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  decided_at        timestamptz,

  CONSTRAINT behavior_flags_target_type CHECK (target_type IN ('tayfa', 'user')),
  CONSTRAINT behavior_flags_tayfa CHECK (
    (target_type = 'tayfa' AND tayfa_id = target_id) OR (target_type = 'user' AND tayfa_id IS NULL)),
  CONSTRAINT behavior_flags_signals CHECK (
    cardinality(signals) BETWEEN 1 AND 3
    AND ((target_type = 'tayfa' AND signals <@ ARRAY['reports', 'growth', 'departures']::text[])
      OR (target_type = 'user' AND signals <@ ARRAY['reports', 'dm_requests']::text[]))),
  CONSTRAINT behavior_flags_counts CHECK (
    (reporters IS NULL OR reporters >= 0) AND (joins IS NULL OR joins >= 0)
    AND (new_account_joins IS NULL OR new_account_joins BETWEEN 0 AND coalesce(joins, 0))
    AND (departures IS NULL OR departures >= 0) AND (admin_blockers IS NULL OR admin_blockers >= 0)
    AND (dm_limit_days IS NULL OR dm_limit_days >= 0)),
  CONSTRAINT behavior_flags_status CHECK (status IN ('open', 'cleared', 'actioned')),
  CONSTRAINT behavior_flags_decided CHECK ((status = 'open') = (decided_at IS NULL))
);

-- Hedef başına bir açık işaret; yeni sinyal bu indeks üzerinden birleşir.
CREATE UNIQUE INDEX behavior_flags_open_target ON behavior_flags (target_type, target_id) WHERE status = 'open';
-- Panel kuyruğu: eskiden yeniye.
CREATE INDEX behavior_flags_open_queue ON behavior_flags (created_at, id) WHERE status = 'open';
-- Son karar (kapanıştan önceki şeyler sayılmaz) ve saklama süresi.
CREATE INDEX behavior_flags_decided ON behavior_flags (target_type, target_id, decided_at) WHERE status <> 'open';
CREATE INDEX behavior_flags_decided_at ON behavior_flags (decided_at) WHERE status <> 'open';
-- Kalıcı silmede cascade için.
CREATE INDEX behavior_flags_tayfa ON behavior_flags (tayfa_id) WHERE tayfa_id IS NOT NULL;

-- Sinyal sorguları son pencereye bakar.
CREATE INDEX reports_created_at_idx ON reports (created_at);
CREATE INDEX memberships_joined_at_active_idx ON memberships (joined_at) WHERE status = 'active';
CREATE INDEX audit_logs_member_left_idx ON audit_logs (created_at) WHERE action = 'member.left';
CREATE INDEX user_blocks_created_at_idx ON user_blocks (created_at);

-- core_app (ADR-0015; varsayılan yetki SELECT ve INSERT'tir, 00016): işaretin
-- hedefi ve açılışı değişmez; yalnızca sinyaller, sayılar, durum ve zamanlar
-- yazılır. Silme: saklama süresi ve hesap silme.
GRANT UPDATE (signals, reporters, joins, new_account_joins, departures, admin_blockers, dm_limit_days, status, updated_at, decided_at)
  ON behavior_flags TO core_app;
GRANT DELETE ON behavior_flags TO core_app;

-- Keşfet: tayfa hedefli açık davranış işareti tayfanın etkinliklerini
-- gizler. Gövde 00072'deki tanımın aynısıdır, yalnızca son koşul eklenmiştir.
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
      AND NOT EXISTS (SELECT 1 FROM behavior_flags bf
                      WHERE bf.status = 'open' AND bf.target_type = 'tayfa' AND bf.target_id = e.tayfa_id)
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
                      WHERE mf.status = 'open'
                        AND ((mf.target_type = 'event' AND mf.target_id = e.id)
                          OR (mf.target_type = 'tayfa' AND mf.target_id = e.tayfa_id)))
  )
$$;
-- +goose StatementEnd

DROP INDEX user_blocks_created_at_idx;
DROP INDEX audit_logs_member_left_idx;
DROP INDEX memberships_joined_at_active_idx;
DROP INDEX reports_created_at_idx;
DROP TABLE behavior_flags;
