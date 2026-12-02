package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/availability"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/legalhold"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/localday"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/moderation"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/notify"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/report"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/txn"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// EscalateReports sends reports that stayed open for report.EscalationAfter
// to the platform (v14 "Platforma yükselen şikâyetler": "Tayfa içinde 7 gün
// boyunca çözülmeyen şikâyetler") and returns how many it escalated. Each
// gets a report.escalated event without an actor (escalation_reason
// unresolved), the platform panel's hook. The tayfa can still resolve the
// report afterwards.
func (s *Service) EscalateReports(ctx context.Context) (int, error) {
	now := s.now()
	return s.drain(ctx, JobReportEscalation, reportBatch, func(q *store.Queries) (int, error) {
		rows, err := q.EscalateUnresolvedReports(ctx, store.EscalateUnresolvedReportsParams{
			Now: ts(now), CreatedBefore: ts(now.Add(-report.EscalationAfter)), N: reportBatch,
		})
		if err != nil {
			return 0, fmt.Errorf("şikâyet yükseltme: %w", err)
		}
		for _, r := range rows {
			tf, rid := id.ID(r.TayfaID.Bytes), id.ID(r.ID.Bytes)
			if err := txn.Event(ctx, q, report.EventEscalated, tf, id.ID{}, txn.Target{Type: "report", ID: rid}, map[string]any{
				"tayfa_id": tf.String(), "report_id": rid.String(),
				"escalation_reason": report.EscalationUnresolved, "priority": r.Priority,
			}); err != nil {
				return 0, err
			}
		}
		return len(rows), nil
	})
}

// ExpireRecords deletes what v14 "Saklama süreleri" keeps for a year:
// reports resolved report.Retention ago (unless the platform still has them
// open or they are under a legal hold) and audit records older than that.
// Expired legal holds end first (ExpireLegalHolds). It returns how many rows it
// deleted. audit_logs only accept the deletion in a transaction that set
// app.retention_job and only for records older than 365 days (migration
// 00011).
func (s *Service) ExpireRecords(ctx context.Context) (int, error) {
	holds, err := s.ExpireLegalHolds(ctx)
	if err != nil {
		return holds, err
	}
	before := ts(s.now().Add(-report.Retention))
	reports, err := s.drain(ctx, JobRetention, retentionBatch, func(q *store.Queries) (int, error) {
		n, err := q.DeleteExpiredReports(ctx, store.DeleteExpiredReportsParams{HandledBefore: before, N: retentionBatch})
		if err != nil {
			return 0, fmt.Errorf("şikâyet saklama: %w", err)
		}
		return int(n), nil //nolint:gosec // at most one batch
	})
	reports += holds
	if err != nil {
		return reports, err
	}
	audits, err := s.drain(ctx, JobRetention, retentionBatch, func(q *store.Queries) (int, error) {
		if err := q.SetAuditRetentionJob(ctx); err != nil {
			return 0, fmt.Errorf("saklama işi: %w", err)
		}
		n, err := q.DeleteExpiredAuditLogs(ctx, store.DeleteExpiredAuditLogsParams{CreatedBefore: before, N: retentionBatch})
		if err != nil {
			return 0, fmt.Errorf("denetim kaydı saklama: %w", err)
		}
		return int(n), nil //nolint:gosec // at most one batch
	})
	if err != nil {
		return reports + audits, err
	}
	// Outcomes of friend requests and invitations live as long as the
	// notifications that show them (issue #192).
	outBefore := ts(s.now().Add(-OutcomeRetention))
	q := store.New(s.cfg.Pool)
	nf, err := q.DeleteOldFriendRequestOutcomes(ctx, outBefore)
	if err != nil {
		return reports + audits, fmt.Errorf("istek sonuçları: %w", err)
	}
	ni, err := q.DeleteOldInvitationOutcomes(ctx, outBefore)
	if err != nil {
		return reports + audits, fmt.Errorf("davet sonuçları: %w", err)
	}
	// "Boşum": past days go (issue #207, ADR-0029). Reads already skip
	// them; at most 31 rows per user exist, so one statement is enough.
	na, err := availability.DeletePast(ctx, q, s.now())
	if err != nil {
		return reports + audits + int(nf) + int(ni), err //nolint:gosec // row counts
	}
	// Keşfet safety net (issue #210, ADR-0033 §13).
	nd, err := s.expireDiscover(ctx, q)
	if err != nil {
		return reports + audits + int(nf) + int(ni) + int(na) + nd, err //nolint:gosec // row counts
	}
	// Join QR tokens live two minutes; their hashes go after a day
	// (issue #264, ADR-0038 §5).
	nq, err := q.DeleteOldJoinQRTokens(ctx, ts(s.now().Add(-JoinQRRetention)))
	if err != nil {
		return reports + audits + int(nf) + int(ni) + int(na) + nd, fmt.Errorf("QR token saklama: %w", err) //nolint:gosec // row counts
	}
	// Now notification counters live two days (issue #265, ADR-0038 §5).
	nn, err := q.DeleteOldNowCounters(ctx, pgtype.Date{Time: localday.Today(s.now().Add(-notify.NowCounterRetention)), Valid: true})
	if err != nil {
		return reports + audits + int(nf) + int(ni) + int(na) + nd + int(nq), fmt.Errorf("şimdi sayacı saklama: %w", err) //nolint:gosec // row counts
	}
	total := reports + audits + int(nf) + int(ni) + int(na) + nd + int(nq) + int(nn) //nolint:gosec // row counts
	nm, err := s.ExpireModerationFlags(ctx)
	return total + nm, err
}

// ExpireModerationFlags closes the open term check flags whose target was
// deleted for good (moderation.FlagTargetGone) and deletes the flags closed
// moderation.FlagRetention ago (T-56, T-61; ADR-0047 "Ek: saklama"). Flags
// whose target, event or tayfa is under a legal hold are left alone
// (ADR-0049). It returns how many rows it changed.
func (s *Service) ExpireModerationFlags(ctx context.Context) (int, error) {
	now := s.now()
	closed, err := s.drain(ctx, JobRetention, retentionBatch, func(q *store.Queries) (int, error) {
		n, err := q.CloseModerationFlagsWithoutTarget(ctx, store.CloseModerationFlagsWithoutTargetParams{Now: ts(now), N: retentionBatch})
		if err != nil {
			return 0, fmt.Errorf("hedefi silinen kelime işareti: %w", err)
		}
		return int(n), nil //nolint:gosec // at most one batch
	})
	if err != nil {
		return closed, err
	}
	gone, err := s.drain(ctx, JobRetention, retentionBatch, func(q *store.Queries) (int, error) {
		n, err := q.DeleteOldModerationFlags(ctx, store.DeleteOldModerationFlagsParams{
			DecidedBefore: ts(now.Add(-moderation.FlagRetention)), N: retentionBatch,
		})
		if err != nil {
			return 0, fmt.Errorf("kelime işareti saklama: %w", err)
		}
		return int(n), nil //nolint:gosec // at most one batch
	})
	return closed + gone, err
}

// JoinQRRetention is how long the hash of a join QR token is kept.
const JoinQRRetention = 24 * time.Hour

// OutcomeRetention is how long the outcome of a friend request or an
// invitation is kept: as long as chat keeps notifications.
const OutcomeRetention = 90 * 24 * time.Hour

// ExpireLegalHolds ends the legal holds whose time is up and deletes the
// ones that ended legalhold.EndedRetention ago with their notice records
// (ADR-0049), and returns how many rows it changed. An ended hold no longer
// keeps anything: what it kept goes with the next purge, if it was deleted.
func (s *Service) ExpireLegalHolds(ctx context.Context) (int, error) {
	now := s.now()
	ended, err := s.drain(ctx, JobRetention, retentionBatch, func(q *store.Queries) (int, error) {
		n, err := q.ExpireLegalHolds(ctx, store.ExpireLegalHoldsParams{Now: ts(now), N: retentionBatch})
		if err != nil {
			return 0, fmt.Errorf("yasal bekletme süresi: %w", err)
		}
		return int(n), nil //nolint:gosec // at most one batch
	})
	if err != nil {
		return ended, err
	}
	gone, err := s.drain(ctx, JobRetention, retentionBatch, func(q *store.Queries) (int, error) {
		n, err := q.DeleteEndedLegalHolds(ctx, store.DeleteEndedLegalHoldsParams{
			EndedBefore: ts(now.Add(-legalhold.EndedRetention)), N: retentionBatch,
		})
		if err != nil {
			return 0, fmt.Errorf("yasal bekletme saklama: %w", err)
		}
		return int(n), nil //nolint:gosec // at most one batch
	})
	return ended + gone, err
}
