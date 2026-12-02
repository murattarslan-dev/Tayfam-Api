-- Davranış sinyalleri (T-15; ADR-0012 "Kötüye kullanım tespiti", ADR-0048).
-- Sinyaller yalnızca sayılardır: içerik, metin ya da kişi listesi okunmaz
-- ve log'a yazılmaz. Bir hedefin son kapanmış işaretinden önce olan şeyler
-- o hedef için sayılmaz (panel "sorun yok" dedikten sonra sayım sıfırdan
-- başlar).

-- Çoklu şikâyet (tayfa): pencerede tayfada (tayfanın kendisi ya da
-- içeriği) şikâyette bulunan farklı kişi sayısı.
-- name: SignalReports :many
SELECT r.tayfa_id, count(DISTINCT r.reporter_id)::int AS reporters
FROM reports r
JOIN tayfas t ON t.id = r.tayfa_id
WHERE r.created_at >= @since::timestamptz
  AND r.reporter_id IS NOT NULL
  AND t.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM behavior_flags f
    WHERE f.target_type = 'tayfa' AND f.target_id = r.tayfa_id
      AND f.status <> 'open' AND f.decided_at > r.created_at)
GROUP BY r.tayfa_id
HAVING count(DISTINCT r.reporter_id) >= @min_reporters::int
ORDER BY r.tayfa_id
LIMIT @n;

-- Çoklu şikâyet (kullanıcı): pencerede kişiyi ya da yazdığı içeriği
-- şikâyet eden farklı kişi sayısı (subject_user_id). Hesabı silinmiş kişi
-- sayılmaz.
-- name: SignalUserReports :many
SELECT r.subject_user_id::uuid AS user_id, count(DISTINCT r.reporter_id)::int AS reporters
FROM reports r
WHERE r.created_at >= @since::timestamptz
  AND r.subject_user_id IS NOT NULL
  AND r.reporter_id IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM user_profiles p WHERE p.user_id = r.subject_user_id AND p.deleted_at IS NOT NULL)
  AND NOT EXISTS (
    SELECT 1 FROM behavior_flags f
    WHERE f.target_type = 'user' AND f.target_id = r.subject_user_id
      AND f.status <> 'open' AND f.decided_at > r.created_at)
GROUP BY r.subject_user_id
HAVING count(DISTINCT r.reporter_id) >= @min_reporters::int
ORDER BY r.subject_user_id
LIMIT @n;

-- Yeni hesaplarla hızlı büyüme: en az min_members aktif üyesi olan ve
-- pencerede en az min_joins katılım alan tayfada pencerede katılanların yüzde min_new_percent'inden fazlasının
-- hesabı new_account_floor'dan sonra açılmış (kimlikler UUIDv7'dir; kimlik
-- açılış zamanına göre sıralanır). Kurucu sayılmaz.
-- name: SignalGrowth :many
WITH joined AS (
  SELECT m.tayfa_id, count(*) AS joins,
         count(*) FILTER (WHERE m.user_id >= @new_account_floor::uuid) AS new_joins
  FROM memberships m
  WHERE m.status = 'active'
    AND m.joined_at >= @since::timestamptz
    AND m.joined_via <> 'creator'
    AND NOT EXISTS (
      SELECT 1 FROM behavior_flags f
      WHERE f.target_type = 'tayfa' AND f.target_id = m.tayfa_id
        AND f.status <> 'open' AND f.decided_at > m.joined_at)
  GROUP BY m.tayfa_id
)
SELECT j.tayfa_id, j.joins::int AS joins, j.new_joins::int AS new_account_joins
FROM joined j
JOIN tayfas t ON t.id = j.tayfa_id
WHERE t.deleted_at IS NULL
  AND j.joins >= @min_joins::int
  AND (SELECT count(*) FROM memberships am WHERE am.tayfa_id = j.tayfa_id AND am.status = 'active') >= @min_members::int
  AND j.new_joins * 100 > j.joins * @min_new_percent::int
ORDER BY j.tayfa_id
LIMIT @n;

-- Toplu çıkış ya da yönetici engeli: pencerenin başında en az min_members
-- üyesi olan (bugünkü aktif üyeler + pencerede ayrılanlar) tayfada
-- ayrılanlar yüzde min_departure_percent'ten fazla, ya da aynı aktif
-- yöneticiyi engelleyen üye (ya da pencerede ayrılmış eski üye) sayısı en
-- az min_admin_blockers.
-- name: SignalDepartures :many
WITH left_members AS (
  SELECT DISTINCT a.tayfa_id, a.target_id AS user_id
  FROM audit_logs a
  WHERE a.action = 'member.left' AND a.created_at >= @since::timestamptz AND a.target_id IS NOT NULL
    AND NOT EXISTS (
      SELECT 1 FROM behavior_flags f
      WHERE f.target_type = 'tayfa' AND f.target_id = a.tayfa_id
        AND f.status <> 'open' AND f.decided_at > a.created_at)
),
blockers AS (
  SELECT DISTINCT am.tayfa_id, ub.blocked_id AS admin_id, ub.blocker_id AS user_id
  FROM user_blocks ub
  JOIN memberships am ON am.user_id = ub.blocked_id AND am.status = 'active' AND am.role = 'admin'
  WHERE ub.created_at >= @since::timestamptz
    AND (EXISTS (SELECT 1 FROM memberships bm
                 WHERE bm.tayfa_id = am.tayfa_id AND bm.user_id = ub.blocker_id AND bm.status = 'active')
      OR EXISTS (SELECT 1 FROM left_members l WHERE l.tayfa_id = am.tayfa_id AND l.user_id = ub.blocker_id))
    AND NOT EXISTS (
      SELECT 1 FROM behavior_flags f
      WHERE f.target_type = 'tayfa' AND f.target_id = am.tayfa_id
        AND f.status <> 'open' AND f.decided_at > ub.created_at)
),
counts AS (
  SELECT t.id AS tayfa_id,
         (SELECT count(*) FROM left_members l WHERE l.tayfa_id = t.id) AS departures,
         coalesce((SELECT max(x.n) FROM (SELECT count(*) AS n FROM blockers b WHERE b.tayfa_id = t.id GROUP BY b.admin_id) x), 0) AS admin_blockers,
         (SELECT count(*) FROM memberships m WHERE m.tayfa_id = t.id AND m.status = 'active') AS members
  FROM tayfas t
  WHERE t.deleted_at IS NULL
    AND t.id IN (SELECT l.tayfa_id FROM left_members l UNION SELECT b.tayfa_id FROM blockers b)
)
SELECT c.tayfa_id, c.departures::int AS departures, c.admin_blockers::int AS admin_blockers
FROM counts c
WHERE c.members + c.departures >= @min_members::int
  AND (c.departures * 100 > (c.members + c.departures) * @min_departure_percent::int
       OR c.admin_blockers >= @min_admin_blockers::int)
ORDER BY c.tayfa_id
LIMIT @n;

-- Tayfa sinyali tayfanın açık işaretine eklenir; açık işaret yoksa yenisi
-- açılır. Sinyaller sıralı ve tekildir; sayılar en yüksek görülen değerdir.
-- name: UpsertTayfaBehaviorFlag :exec
INSERT INTO behavior_flags (id, target_type, target_id, tayfa_id, signals, reporters, joins, new_account_joins,
                            departures, admin_blockers, created_at, updated_at)
VALUES (@id, 'tayfa', @tayfa_id, @tayfa_id, @signals::text[], sqlc.narg('reporters')::int, sqlc.narg('joins')::int,
        sqlc.narg('new_account_joins')::int, sqlc.narg('departures')::int, sqlc.narg('admin_blockers')::int,
        @now::timestamptz, @now::timestamptz)
ON CONFLICT (target_type, target_id) WHERE status = 'open' DO UPDATE
SET signals = ARRAY(SELECT DISTINCT s FROM unnest(behavior_flags.signals || EXCLUDED.signals) AS s ORDER BY s),
    reporters = greatest(behavior_flags.reporters, EXCLUDED.reporters),
    joins = greatest(behavior_flags.joins, EXCLUDED.joins),
    new_account_joins = greatest(behavior_flags.new_account_joins, EXCLUDED.new_account_joins),
    departures = greatest(behavior_flags.departures, EXCLUDED.departures),
    admin_blockers = greatest(behavior_flags.admin_blockers, EXCLUDED.admin_blockers),
    updated_at = EXCLUDED.updated_at;

-- Kişi sinyali (şikâyet ya da chat'in istek sayımı). Hesabı silinmiş kişi
-- işaretlenmez. counted_since verilirse (chat'in penceresi) kararı ondan
-- sonra verilmiş kişi de işaretlenmez.
-- name: UpsertUserBehaviorFlag :execrows
INSERT INTO behavior_flags (id, target_type, target_id, signals, reporters, dm_limit_days, created_at, updated_at)
SELECT @id, 'user', @user_id::uuid, @signals::text[], sqlc.narg('reporters')::int, sqlc.narg('dm_limit_days')::int,
       @now::timestamptz, @now::timestamptz
WHERE NOT EXISTS (
    SELECT 1 FROM user_profiles p WHERE p.user_id = @user_id::uuid AND p.deleted_at IS NOT NULL)
  AND (sqlc.narg('counted_since')::timestamptz IS NULL OR NOT EXISTS (
    SELECT 1 FROM behavior_flags f
    WHERE f.target_type = 'user' AND f.target_id = @user_id::uuid
      AND f.status <> 'open' AND f.decided_at > sqlc.narg('counted_since')::timestamptz))
ON CONFLICT (target_type, target_id) WHERE status = 'open' DO UPDATE
SET signals = ARRAY(SELECT DISTINCT s FROM unnest(behavior_flags.signals || EXCLUDED.signals) AS s ORDER BY s),
    reporters = greatest(behavior_flags.reporters, EXCLUDED.reporters),
    dm_limit_days = greatest(behavior_flags.dm_limit_days, EXCLUDED.dm_limit_days),
    updated_at = EXCLUDED.updated_at;

-- Kapanmış işaretler kararından bir yıl sonra silinir.
-- name: DeleteOldBehaviorFlags :execrows
DELETE FROM behavior_flags WHERE status <> 'open' AND decided_at < @decided_before::timestamptz;

-- Hesap silme (user.deleted): kişi hedefli işaretler.
-- name: DeleteUserBehaviorFlags :exec
DELETE FROM behavior_flags WHERE target_type = 'user' AND target_id = @user_id;

-- Panel.

-- Açık işaretler, eskiden yeniye, en fazla 200; tayfanın adı ve durumu ya
-- da kişinin görünen adı.
-- name: AdminListBehaviorFlags :many
SELECT f.id, f.target_type, f.target_id, f.signals, f.reporters, f.joins, f.new_account_joins,
       f.departures, f.admin_blockers, f.dm_limit_days, f.created_at, f.updated_at,
       t.name AS tayfa_name, t.deleted_at AS tayfa_deleted_at, t.suspended_at AS tayfa_suspended_at,
       (SELECT count(*) FROM memberships m WHERE m.tayfa_id = f.tayfa_id AND m.status = 'active')::int AS active_members,
       p.display_name AS user_name
FROM behavior_flags f
LEFT JOIN tayfas t ON t.id = f.tayfa_id
LEFT JOIN user_profiles p ON f.target_type = 'user' AND p.user_id = f.target_id
WHERE f.status = 'open'
ORDER BY f.created_at, f.id
LIMIT 200;

-- name: AdminLockBehaviorFlag :one
SELECT id, target_type, target_id, status
FROM behavior_flags
WHERE id = @id
FOR UPDATE;

-- name: AdminDecideBehaviorFlag :execrows
UPDATE behavior_flags
SET status = @status, decided_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE id = @id AND status = 'open';
