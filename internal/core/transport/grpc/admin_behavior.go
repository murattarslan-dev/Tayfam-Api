package grpc

import (
	"context"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/admin"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/signals"
)

// Behavior signals on the platform panel (T-15; ADR-0048). The app layer
// (package admin) checks everything; this file only converts.

var behaviorSignals = map[string]corev1.BehaviorSignal{
	signals.Reports:    corev1.BehaviorSignal_BEHAVIOR_SIGNAL_REPORTS,
	signals.Growth:     corev1.BehaviorSignal_BEHAVIOR_SIGNAL_GROWTH,
	signals.Departures: corev1.BehaviorSignal_BEHAVIOR_SIGNAL_DEPARTURES,
	signals.DMRequests: corev1.BehaviorSignal_BEHAVIOR_SIGNAL_DM_REQUESTS,
}

// ListBehaviorFlags implements corev1.AdminServiceServer.
func (s *AdminServer) ListBehaviorFlags(ctx context.Context, _ *corev1.ListBehaviorFlagsRequest) (*corev1.ListBehaviorFlagsResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	flags, err := s.app.ListBehaviorFlags(ctx, c)
	if err != nil {
		return nil, errorStatus(ctx, s.log, err)
	}
	out := &corev1.ListBehaviorFlagsResponse{Flags: make([]*corev1.BehaviorFlag, 0, len(flags))}
	for _, f := range flags {
		pb := &corev1.BehaviorFlag{
			FlagId:    f.ID.String(),
			Reporters: int32(f.Reporters), Joins: int32(f.Joins), NewAccountJoins: int32(f.NewAccountJoins), // #nosec G115 -- database integers
			Departures: int32(f.Departures), AdminBlockers: int32(f.AdminBlockers), DmLimitDays: int32(f.DMLimitDays), // #nosec G115 -- database integers
			CreateTime: tsOrNil(f.CreatedAt), UpdateTime: tsOrNil(f.UpdatedAt),
		}
		if f.TargetType == admin.SignalTargetTayfa {
			pb.TayfaId, pb.TayfaName, pb.ActiveMembers = f.TargetID.String(), f.TayfaName, int32(f.ActiveMembers) // #nosec G115 -- member count
			pb.TayfaDeleted, pb.TayfaSuspended = f.TayfaDeleted, f.TayfaSuspended
		} else {
			pb.UserId, pb.UserDisplayName = f.TargetID.String(), f.UserName
		}
		for _, sig := range f.Signals {
			pb.Signals = append(pb.Signals, behaviorSignals[sig])
		}
		out.Flags = append(out.Flags, pb)
	}
	return out, nil
}

// DecideBehaviorFlag implements corev1.AdminServiceServer.
func (s *AdminServer) DecideBehaviorFlag(ctx context.Context, req *corev1.DecideBehaviorFlagRequest) (*corev1.DecideBehaviorFlagResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	flag, err := parseID(req.GetFlagId(), "flag_id")
	if err != nil {
		return nil, err
	}
	decision := reverse(moderationDecisions, req.GetDecision())
	if err := s.app.DecideBehaviorFlag(ctx, c, flag, decision, req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.DecideBehaviorFlagResponse{}, nil
}
