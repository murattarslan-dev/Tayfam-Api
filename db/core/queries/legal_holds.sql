-- Delil dondurma ve yetkili makama bildirim kaydı (issue #378; ADR-0012,
-- ADR-0049). Bekletmenin etkisi legal_hold_blocks() ile kalıcı silme,
-- hesap silme, dosya silme ve şikâyet saklama sorgularındadır.

-- Bekletmenin hedefi olarak bir içeriğin tayfası ve kalıcı silinince onu
-- cascade ile götürecek üst kaydı. Silinmiş (henüz kalıcı silinmemiş)
-- içerik de bulunur: delil çoğunlukla kaldırılmış içeriktir.
-- name: LegalHoldContent :one
SELECT x.tayfa_id::uuid AS tayfa_id, x.parent_id::uuid AS parent_id
FROM (
  SELECT 'announcement'::text AS t, a.tayfa_id, NULL::uuid AS parent_id FROM announcements a WHERE a.id = @id::uuid
  UNION ALL SELECT 'event', e.tayfa_id, NULL::uuid FROM events e WHERE e.id = @id::uuid
  UNION ALL SELECT 'question', q.tayfa_id, NULL::uuid FROM questions q WHERE q.id = @id::uuid
  UNION ALL SELECT 'answer', an.tayfa_id, an.question_id FROM answers an WHERE an.id = @id::uuid
  UNION ALL SELECT 'poll', p.tayfa_id, NULL::uuid FROM polls p WHERE p.id = @id::uuid
  UNION ALL SELECT 'log_entry', ev.tayfa_id, l.event_id FROM event_log_entries l JOIN events ev ON ev.id = l.event_id WHERE l.id = @id::uuid
  UNION ALL SELECT 'event_photo', ev.tayfa_id, ph.event_id FROM event_photos ph JOIN events ev ON ev.id = ph.event_id WHERE ph.id = @id::uuid
  UNION ALL SELECT 'event_question', ev.tayfa_id, eq.event_id FROM event_questions eq JOIN events ev ON ev.id = eq.event_id WHERE eq.id = @id::uuid
  UNION ALL SELECT 'daily_item', d.tayfa_id, NULL::uuid FROM tayfa_daily_items d WHERE d.id = @id::uuid
  UNION ALL SELECT 'library_item', li.tayfa_id, NULL::uuid FROM library_items li WHERE li.id = @id::uuid
  UNION ALL SELECT 'material', m.tayfa_id, NULL::uuid FROM materials m WHERE m.id = @id::uuid
  UNION ALL SELECT 'garage_vehicle', NULL::uuid, NULL::uuid FROM garage_vehicles g WHERE g.id = @id::uuid
) x
WHERE x.t = @target_type::text
LIMIT 1;

-- Panelin ve otomatik bekletmenin okuduğu şikâyet alanları.
-- name: LegalHoldReport :one
SELECT id, tayfa_id, target_type, target_id, reason
FROM reports
WHERE id = @id;

-- name: LegalHoldTayfaExists :one
SELECT EXISTS (SELECT 1 FROM tayfas WHERE id = @id) AS found;

-- Hedefin açık bekletmesi varsa yeni satır açılmaz (hedef başına bir açık
-- bekletme); boş sonuç döner.
-- name: InsertLegalHold :many
INSERT INTO legal_holds (id, target_type, target_id, tayfa_id, parent_id, report_id, category, source, created_at, expires_at)
VALUES (@id, @target_type, @target_id, sqlc.narg('tayfa_id'), sqlc.narg('parent_id'), sqlc.narg('report_id'),
        @category, @source, @now::timestamptz, @expires_at)
ON CONFLICT (target_id) WHERE released_at IS NULL DO NOTHING
RETURNING id;

-- name: ActiveLegalHoldOf :one
SELECT id FROM legal_holds WHERE target_id = @target_id AND released_at IS NULL;

-- name: LockLegalHold :one
SELECT id, target_type, target_id, tayfa_id, report_id, expires_at, released_at
FROM legal_holds
WHERE id = @id
FOR UPDATE;

-- name: ExtendLegalHold :execrows
UPDATE legal_holds SET expires_at = @expires_at
WHERE id = @id AND released_at IS NULL;

-- name: ReleaseLegalHold :execrows
UPDATE legal_holds SET released_at = @now::timestamptz, release_kind = 'panel'
WHERE id = @id AND released_at IS NULL;

-- name: InsertLegalHoldNotice :exec
INSERT INTO legal_hold_notices (id, hold_id, kind, authority, occurred_on, reference, created_at)
VALUES (@id, @hold_id, @kind, @authority, @occurred_on, sqlc.narg('reference'), @now::timestamptz);

-- Panel: önce açık bekletmeler (süresi en yakın önce), sonra bitenler (en
-- yeni önce); en fazla 200.
-- name: AdminListLegalHolds :many
SELECT h.id, h.target_type, h.target_id, h.tayfa_id, h.parent_id, h.report_id, h.category, h.source,
       h.created_at, h.expires_at, h.released_at, h.release_kind, t.name AS tayfa_name
FROM legal_holds h
LEFT JOIN tayfas t ON t.id = h.tayfa_id
ORDER BY h.released_at IS NOT NULL, h.expires_at, h.released_at DESC, h.id
LIMIT 200;

-- name: AdminListLegalHoldNotices :many
SELECT id, hold_id, kind, authority, occurred_on, reference, created_at
FROM legal_hold_notices
WHERE hold_id = ANY (@hold_ids::uuid[])
ORDER BY hold_id, occurred_on, created_at, id;

-- Saklama işi: süresi dolan bekletme kendiliğinden kalkar.
-- name: ExpireLegalHolds :execrows
UPDATE legal_holds SET released_at = @now::timestamptz, release_kind = 'expired'
WHERE id IN (
  SELECT x.id FROM legal_holds x
  WHERE x.released_at IS NULL AND x.expires_at <= @now::timestamptz
  ORDER BY x.expires_at, x.id LIMIT @n FOR UPDATE SKIP LOCKED);

-- Biten bekletme ve bildirim kayıtları (cascade) saklama süresinden sonra
-- silinir.
-- name: DeleteEndedLegalHolds :execrows
DELETE FROM legal_holds WHERE id IN (
  SELECT x.id FROM legal_holds x
  WHERE x.released_at <= @ended_before
  ORDER BY x.released_at, x.id LIMIT @n FOR UPDATE SKIP LOCKED);
