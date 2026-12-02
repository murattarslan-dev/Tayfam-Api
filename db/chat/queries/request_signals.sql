-- Davranış sinyali: yabancılara toplu mesaj isteği (T-15; ADR-0012
-- "Kötüye kullanım tespiti", ADR-0048; proje dokümanı 06-moderasyon §3:
-- günlük istek sınırına 7 günde 3 kez ulaşmak). Pencerede, istek olarak
-- açtığı konuşma sayısı bir günde (Europe/Istanbul) daily_requests'e
-- ulaşan günlerin sayısı min_days'e ulaşan kişiler. Reddedilen istekler de
-- sayılır. Yalnızca kimlik ve sayı okunur; mesaj ve karşı taraf okunmaz.
-- Hesabı silinen kişinin requested_by alanı boştur, sayılmaz.
-- name: CountRequestLimitDays :many
WITH days AS (
  SELECT requested_by, (created_at AT TIME ZONE 'Europe/Istanbul')::date AS day
  FROM dm_conversations
  WHERE requested_by IS NOT NULL AND created_at >= @since::timestamptz
  GROUP BY requested_by, (created_at AT TIME ZONE 'Europe/Istanbul')::date
  HAVING count(*) >= @daily_requests::int
)
SELECT requested_by::uuid AS user_id, count(*)::int AS limit_days
FROM days
GROUP BY requested_by
HAVING count(*) >= @min_days::int
ORDER BY requested_by
LIMIT @n;
