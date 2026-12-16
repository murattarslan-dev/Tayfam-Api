-- Meta veri kelime filtresi (issue #372; ADR-0012, ADR-0047). Terim
-- listesinin içeriği log'a ve denetim kaydına yazılmaz.

-- Yazma anındaki kontrol bütün listeyi okur; liste küçüktür (panelden elle
-- girilir).
-- name: ListModerationTerms :many
SELECT id, term, match, category
FROM moderation_terms
ORDER BY term, match;

-- Yeni eşleşme hedefin açık işaretine eklenir; açık işaret yoksa yenisi
-- açılır. Kategoriler sıralı ve tekildir. Hedef türü ve kimliği
-- (target_type, target_id) işareti tanımlar; tayfa ve etkinlik bağlamdır
-- (garaj aracında tayfa yoktur).
-- name: UpsertModerationFlag :exec
INSERT INTO moderation_flags (id, target_type, target_id, tayfa_id, event_id, categories, created_at, updated_at)
VALUES (@id, @target_type, @target_id, sqlc.narg('tayfa_id'), sqlc.narg('event_id'), @categories::text[], @now::timestamptz, @now::timestamptz)
ON CONFLICT (target_type, target_id) WHERE status = 'open' DO UPDATE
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

-- Açık işaretler, eskiden yeniye, en fazla 200. Tayfa ve etkinlik
-- hedeflerinin güncel metni burada; diğer türlerin metni
-- AdminModerationTargetTexts ile okunur. Silinmiş (henüz kalıcı
-- silinmemiş) hedef de listelenir ki işaret kapatılabilsin.
-- name: AdminListModerationFlags :many
SELECT f.id, f.target_type, f.target_id, f.tayfa_id, f.event_id, f.categories, f.created_at, f.updated_at,
       t.name AS tayfa_name, t.description AS tayfa_description,
       t.deleted_at AS tayfa_deleted_at, t.suspended_at AS tayfa_suspended_at,
       e.title AS event_title, e.description AS event_description, e.deleted_at AS event_deleted_at
FROM moderation_flags f
LEFT JOIN tayfas t ON t.id = f.tayfa_id
LEFT JOIN events e ON e.id = f.event_id
WHERE f.status = 'open'
ORDER BY f.created_at, f.id
LIMIT 200;

-- İkinci aşamanın ve T-59'un hedef türlerinin güncel metni (ADR-0047 ek): hedef
-- başına alan alan bir satır. Satırı olmayan hedef kalıcı silinmiştir.
-- `deleted`: hedef silinmiş ya da geri çekilmiş (metni boşalmış olabilir).
-- name: AdminModerationTargetTexts :many
SELECT 'question'::text AS target_type, q.id AS target_id, 'title'::text AS field, q.title AS body, (q.deleted_at IS NOT NULL)::boolean AS deleted, NULL::uuid AS owner_id
FROM questions q WHERE q.id = ANY(@question_ids::uuid[])
UNION ALL
SELECT 'question', q.id, 'body', q.body, q.deleted_at IS NOT NULL, NULL
FROM questions q WHERE q.id = ANY(@question_ids::uuid[])
UNION ALL
SELECT 'answer', a.id, 'body', a.body, a.deleted_at IS NOT NULL, NULL
FROM answers a WHERE a.id = ANY(@answer_ids::uuid[])
UNION ALL
SELECT 'library_item', l.id, 'name', l.name, l.status = 'withdrawn', NULL
FROM library_items l WHERE l.id = ANY(@library_item_ids::uuid[])
UNION ALL
SELECT 'library_item', l.id, 'note', coalesce(l.note, ''), l.status = 'withdrawn', NULL
FROM library_items l WHERE l.id = ANY(@library_item_ids::uuid[])
UNION ALL
SELECT 'material', m.id, 'title', m.title, m.deleted_at IS NOT NULL, NULL
FROM materials m WHERE m.id = ANY(@material_ids::uuid[])
UNION ALL
SELECT 'material', m.id, 'url', coalesce(m.url, ''), m.deleted_at IS NOT NULL, NULL
FROM materials m WHERE m.id = ANY(@material_ids::uuid[])
UNION ALL
SELECT 'garage_vehicle', g.id, 'make', g.make, g.deleted_at IS NOT NULL, g.owner_id
FROM garage_vehicles g WHERE g.id = ANY(@garage_vehicle_ids::uuid[])
UNION ALL
SELECT 'garage_vehicle', g.id, 'model', coalesce(g.model, ''), g.deleted_at IS NOT NULL, g.owner_id
FROM garage_vehicles g WHERE g.id = ANY(@garage_vehicle_ids::uuid[])
UNION ALL
SELECT 'garage_vehicle', g.id, 'color', coalesce(g.color, ''), g.deleted_at IS NOT NULL, g.owner_id
FROM garage_vehicles g WHERE g.id = ANY(@garage_vehicle_ids::uuid[])
UNION ALL
SELECT 'garage_vehicle', g.id, 'note', coalesce(g.note, ''), g.deleted_at IS NOT NULL, g.owner_id
FROM garage_vehicles g WHERE g.id = ANY(@garage_vehicle_ids::uuid[])
UNION ALL
SELECT 'event_guest', gp.id, 'nickname', coalesce(gp.nickname, ''), gp.nickname IS NULL, NULL
FROM event_guest_players gp WHERE gp.id = ANY(@event_guest_ids::uuid[])
UNION ALL
SELECT 'event_vote_option', o.id, 'label', o.label, false, NULL
FROM event_vote_options o WHERE o.id = ANY(@event_vote_option_ids::uuid[])
UNION ALL
SELECT 'event_question', eq.id, 'body', eq.body, eq.deleted_at IS NOT NULL, NULL
FROM event_questions eq WHERE eq.id = ANY(@event_question_ids::uuid[])
UNION ALL
SELECT 'daily_item', d.id, 'body', d.body, d.deleted_at IS NOT NULL, NULL
FROM tayfa_daily_items d WHERE d.id = ANY(@daily_item_ids::uuid[])
UNION ALL
SELECT 'daily_item', d.id, 'attribution', coalesce(d.attribution, ''), d.deleted_at IS NOT NULL, NULL
FROM tayfa_daily_items d WHERE d.id = ANY(@daily_item_ids::uuid[])
UNION ALL
SELECT 'home_countdown', w.tayfa_id, 'title', coalesce(w.config ->> 'title', ''), NOT w.enabled, NULL
FROM tayfa_home_widgets w WHERE w.widget_key = 'countdown' AND w.tayfa_id = ANY(@home_countdown_ids::uuid[])
UNION ALL
-- Tayfa anketi: seçenek başına bir satır, sıralı (T-59). Anket değişmez.
SELECT po.target_type, po.target_id, po.field, po.body, po.deleted, po.owner_id FROM (
  SELECT 'poll'::text AS target_type, p.id AS target_id, 'option'::text AS field, o.text AS body,
         p.deleted_at IS NOT NULL AS deleted, NULL::uuid AS owner_id
  FROM polls p JOIN poll_options o ON o.poll_id = p.id
  WHERE p.id = ANY(@poll_ids::uuid[])
  ORDER BY p.id, o.position
) po
UNION ALL
-- Soru-Cevap etiketi (T-59); etiket kalıcı silinir, silinmiş hali yoktur.
SELECT 'tag', g.id, 'name', g.name, false, NULL
FROM tags g WHERE g.id = ANY(@tag_ids::uuid[]);

-- name: AdminLockModerationFlag :one
SELECT id, target_type, target_id, tayfa_id, event_id, status
FROM moderation_flags
WHERE id = @id
FOR UPDATE;

-- name: AdminDecideModerationFlag :execrows
UPDATE moderation_flags
SET status = @status, decided_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE id = @id AND status = 'open';

-- Garaj aracı işaretinin kararı denetim kaydında aracın sahibini hedef
-- gösterir (identity'nin hedef türleri arasında araç yoktur).
-- name: AdminGarageVehicleOwner :one
SELECT owner_id FROM garage_vehicles WHERE id = @id;

-- Saklama (T-56, T-61; ADR-0047 "Ek: saklama ve hedefi kalıcı silinen
-- işaret").

-- Hedefi kalıcı silinmiş açık işaret 'target_gone' ile kendiliğinden
-- kapanır. Tayfa ve etkinlik işaretleri cascade ile gittiği için yalnızca
-- ikinci aşamanın türlerine bakılır. Yasal bekletmesi olan hedefin
-- (hedefin kendisi, etkinliği ya da tayfası) işaretine dokunulmaz.
-- name: CloseModerationFlagsWithoutTarget :execrows
UPDATE moderation_flags
SET status = 'target_gone', decided_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE id IN (
    SELECT f.id FROM moderation_flags f
    WHERE f.status = 'open' AND f.target_type NOT IN ('tayfa', 'event')
      AND NOT CASE f.target_type
        WHEN 'question' THEN EXISTS (SELECT 1 FROM questions x WHERE x.id = f.target_id)
        WHEN 'answer' THEN EXISTS (SELECT 1 FROM answers x WHERE x.id = f.target_id)
        WHEN 'library_item' THEN EXISTS (SELECT 1 FROM library_items x WHERE x.id = f.target_id)
        WHEN 'material' THEN EXISTS (SELECT 1 FROM materials x WHERE x.id = f.target_id)
        WHEN 'garage_vehicle' THEN EXISTS (SELECT 1 FROM garage_vehicles x WHERE x.id = f.target_id)
        WHEN 'event_guest' THEN EXISTS (SELECT 1 FROM event_guest_players x WHERE x.id = f.target_id)
        WHEN 'event_vote_option' THEN EXISTS (SELECT 1 FROM event_vote_options x WHERE x.id = f.target_id)
        WHEN 'event_question' THEN EXISTS (SELECT 1 FROM event_questions x WHERE x.id = f.target_id)
        WHEN 'daily_item' THEN EXISTS (SELECT 1 FROM tayfa_daily_items x WHERE x.id = f.target_id)
        WHEN 'home_countdown' THEN EXISTS (SELECT 1 FROM tayfa_home_widgets x
                                           WHERE x.tayfa_id = f.target_id AND x.widget_key = 'countdown')
        WHEN 'poll' THEN EXISTS (SELECT 1 FROM polls x WHERE x.id = f.target_id)
        WHEN 'tag' THEN EXISTS (SELECT 1 FROM tags x WHERE x.id = f.target_id)
        ELSE true
      END
      AND NOT legal_hold_blocks(f.target_id, f.tayfa_id)
      AND (f.event_id IS NULL OR NOT legal_hold_blocks(f.event_id, f.tayfa_id))
    ORDER BY f.created_at, f.id
    LIMIT @n
    FOR UPDATE SKIP LOCKED
  )
  AND status = 'open';

-- Kapanmış işaret kararından bir yıl sonra silinir (behavior_flags ile
-- aynı, ADR-0048); yasal bekletmesi olan hedefin işareti kalır.
-- name: DeleteOldModerationFlags :execrows
DELETE FROM moderation_flags
WHERE id IN (
    SELECT f.id FROM moderation_flags f
    WHERE f.status <> 'open' AND f.decided_at < @decided_before::timestamptz
      AND NOT legal_hold_blocks(f.target_id, f.tayfa_id)
      AND (f.event_id IS NULL OR NOT legal_hold_blocks(f.event_id, f.tayfa_id))
    ORDER BY f.decided_at, f.id
    LIMIT @n
    FOR UPDATE SKIP LOCKED
  )
  AND status <> 'open';
