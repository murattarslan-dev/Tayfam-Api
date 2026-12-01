-- Meta veri kelime filtresi (issue #372; ADR-0012, ADR-0047). Terim
-- listesinin içeriği log'a ve denetim kaydına yazılmaz.

-- Yazma anındaki kontrol bütün listeyi okur; liste küçüktür (panelden elle
-- girilir).
-- name: ListModerationTerms :many
SELECT id, term, match, category
FROM moderation_terms
ORDER BY term, match;

-- Yeni eşleşme hedefin açık işaretine eklenir; açık işaret yoksa yenisi
-- açılır. Kategoriler sıralı ve tekildir.
-- name: UpsertModerationFlag :exec
INSERT INTO moderation_flags (id, tayfa_id, event_id, categories, created_at, updated_at)
VALUES (@id, @tayfa_id, sqlc.narg('event_id'), @categories::text[], @now::timestamptz, @now::timestamptz)
ON CONFLICT (target_id) WHERE status = 'open' DO UPDATE
SET categories = ARRAY(SELECT DISTINCT c FROM unnest(moderation_flags.categories || EXCLUDED.categories) AS c ORDER BY c),
    updated_at = EXCLUDED.updated_at;

-- Panel.

-- name: AdminListModerationTerms :many
SELECT id, term, match, category, created_at
FROM moderation_terms
ORDER BY category, term, match;

-- name: AdminInsertModerationTerm :execrows
INSERT INTO moderation_terms (id, term, match, category)
VALUES (@id, @term, @match, @category)
ON CONFLICT (term, match) DO NOTHING;

-- name: AdminDeleteModerationTerm :execrows
DELETE FROM moderation_terms WHERE id = @id;

-- Açık işaretler, eskiden yeniye, en fazla 200. Hedefin güncel metni
-- gösterilir; silinmiş (henüz kalıcı silinmemiş) hedef de listelenir ki
-- işaret kapatılabilsin.
-- name: AdminListModerationFlags :many
SELECT f.id, f.tayfa_id, f.event_id, f.categories, f.created_at, f.updated_at,
       t.name AS tayfa_name, t.description AS tayfa_description,
       t.deleted_at AS tayfa_deleted_at, t.suspended_at AS tayfa_suspended_at,
       e.title AS event_title, e.description AS event_description, e.deleted_at AS event_deleted_at
FROM moderation_flags f
JOIN tayfas t ON t.id = f.tayfa_id
LEFT JOIN events e ON e.id = f.event_id
WHERE f.status = 'open'
ORDER BY f.created_at, f.id
LIMIT 200;

-- name: AdminLockModerationFlag :one
SELECT id, tayfa_id, event_id, status
FROM moderation_flags
WHERE id = @id
FOR UPDATE;

-- name: AdminDecideModerationFlag :execrows
UPDATE moderation_flags
SET status = @status, decided_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE id = @id AND status = 'open';
