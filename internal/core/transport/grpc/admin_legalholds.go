package grpc

import (
	"context"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/admin"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/legalhold"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Legal hold on the platform panel (issue #378; ADR-0049). The app layer
// (package admin) checks everything; this file only converts. An enum
// value this version does not know becomes an empty string, which the
// checks refuse with the field's problem (catalogError).

var legalHoldTargets = map[string]corev1.LegalHoldTarget{
	legalhold.TargetTayfa:  corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_TAYFA,
	legalhold.TargetReport: corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_REPORT,
	"announcement":         corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_ANNOUNCEMENT,
	"event":                corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT,
	"question":             corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_QUESTION,
	"answer":               corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_ANSWER,
	"poll":                 corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_POLL,
	"log_entry":            corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_LOG_ENTRY,
	"event_photo":          corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT_PHOTO,
	"event_question":       corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT_QUESTION,
	"daily_item":           corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_DAILY_ITEM,
	"library_item":         corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_LIBRARY_ITEM,
	"material":             corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_MATERIAL,
	"garage_vehicle":       corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_GARAGE_VEHICLE,
}

var legalHoldCategories = map[string]corev1.LegalHoldCategory{
	legalhold.CategoryChildSafety:      corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CHILD_SAFETY,
	legalhold.CategoryViolence:         corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_VIOLENCE,
	legalhold.CategoryCrime:            corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CRIME,
	legalhold.CategoryAuthorityRequest: corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_AUTHORITY_REQUEST,
	legalhold.CategoryOther:            corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_OTHER,
}

var legalHoldSources = map[string]corev1.LegalHoldSource{
	legalhold.SourceReport: corev1.LegalHoldSource_LEGAL_HOLD_SOURCE_REPORT,
	legalhold.SourcePanel:  corev1.LegalHoldSource_LEGAL_HOLD_SOURCE_PANEL,
}

var legalHoldEnds = map[string]corev1.LegalHoldEnd{
	legalhold.ReleasePanel:   corev1.LegalHoldEnd_LEGAL_HOLD_END_RELEASED,
	legalhold.ReleaseExpired: corev1.LegalHoldEnd_LEGAL_HOLD_END_EXPIRED,
}

var legalNoticeKinds = map[string]corev1.LegalNoticeKind{
	legalhold.NoticeReport:   corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REPORT,
	legalhold.NoticeRequest:  corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REQUEST,
	legalhold.NoticeDelivery: corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_DELIVERY,
}

var legalAuthorities = map[string]corev1.LegalAuthority{
	legalhold.AuthorityEmergency:   corev1.LegalAuthority_LEGAL_AUTHORITY_EMERGENCY,
	legalhold.AuthorityBTK:         corev1.LegalAuthority_LEGAL_AUTHORITY_BTK,
	legalhold.AuthorityProsecutor:  corev1.LegalAuthority_LEGAL_AUTHORITY_PROSECUTOR,
	legalhold.AuthorityPolice:      corev1.LegalAuthority_LEGAL_AUTHORITY_POLICE,
	legalhold.AuthorityGendarmerie: corev1.LegalAuthority_LEGAL_AUTHORITY_GENDARMERIE,
	legalhold.AuthorityCourt:       corev1.LegalAuthority_LEGAL_AUTHORITY_COURT,
	legalhold.AuthorityOther:       corev1.LegalAuthority_LEGAL_AUTHORITY_OTHER,
}

// ListLegalHolds implements corev1.AdminServiceServer.
func (s *AdminServer) ListLegalHolds(ctx context.Context, _ *corev1.ListLegalHoldsRequest) (*corev1.ListLegalHoldsResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	holds, err := s.app.ListLegalHolds(ctx, c)
	if err != nil {
		return nil, errorStatus(ctx, s.log, err)
	}
	out := &corev1.ListLegalHoldsResponse{Holds: make([]*corev1.LegalHold, 0, len(holds))}
	for _, h := range holds {
		out.Holds = append(out.Holds, legalHoldPB(h))
	}
	return out, nil
}

func legalHoldPB(h admin.LegalHold) *corev1.LegalHold {
	pb := &corev1.LegalHold{
		HoldId: h.ID.String(), TargetType: legalHoldTargets[h.TargetType], TargetId: h.Target.String(),
		TayfaName: h.TayfaName, Category: legalHoldCategories[h.Category], Source: legalHoldSources[h.Source],
		CreateTime: tsOrNil(h.CreatedAt), ExpireTime: tsOrNil(h.ExpiresAt), EndTime: tsOrNil(h.EndedAt),
		End: legalHoldEnds[h.ReleaseKind], Notices: make([]*corev1.LegalHoldNotice, 0, len(h.Notices)),
	}
	if h.Tayfa != (id.ID{}) {
		pb.TayfaId = h.Tayfa.String()
	}
	if h.Report != (id.ID{}) {
		pb.ReportId = h.Report.String()
	}
	for _, n := range h.Notices {
		pb.Notices = append(pb.Notices, &corev1.LegalHoldNotice{
			NoticeId: n.ID.String(), Kind: legalNoticeKinds[n.Kind], Authority: legalAuthorities[n.Authority],
			OccurredOn: n.OccurredOn, Reference: n.Reference, CreateTime: tsOrNil(n.CreatedAt),
		})
	}
	return pb
}

// PlaceLegalHold implements corev1.AdminServiceServer.
func (s *AdminServer) PlaceLegalHold(ctx context.Context, req *corev1.PlaceLegalHoldRequest) (*corev1.PlaceLegalHoldResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	var report, tayfa id.ID
	if req.GetReportId() != "" {
		if report, err = parseID(req.GetReportId(), "report_id"); err != nil {
			return nil, err
		}
	}
	if req.GetTayfaId() != "" {
		if tayfa, err = parseID(req.GetTayfaId(), "tayfa_id"); err != nil {
			return nil, err
		}
	}
	category := reverse(legalHoldCategories, req.GetCategory())
	hold, created, err := s.app.PlaceLegalHold(ctx, c, report, tayfa, category, int(req.GetDays()), req.GetReason())
	if err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.PlaceLegalHoldResponse{HoldId: hold.String(), Created: created}, nil
}

// ExtendLegalHold implements corev1.AdminServiceServer.
func (s *AdminServer) ExtendLegalHold(ctx context.Context, req *corev1.ExtendLegalHoldRequest) (*corev1.ExtendLegalHoldResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	hold, err := parseID(req.GetHoldId(), "hold_id")
	if err != nil {
		return nil, err
	}
	if err := s.app.ExtendLegalHold(ctx, c, hold, int(req.GetDays()), req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.ExtendLegalHoldResponse{}, nil
}

// ReleaseLegalHold implements corev1.AdminServiceServer.
func (s *AdminServer) ReleaseLegalHold(ctx context.Context, req *corev1.ReleaseLegalHoldRequest) (*corev1.ReleaseLegalHoldResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	hold, err := parseID(req.GetHoldId(), "hold_id")
	if err != nil {
		return nil, err
	}
	if err := s.app.ReleaseLegalHold(ctx, c, hold, req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.ReleaseLegalHoldResponse{}, nil
}

// AddLegalHoldNotice implements corev1.AdminServiceServer.
func (s *AdminServer) AddLegalHoldNotice(ctx context.Context, req *corev1.AddLegalHoldNoticeRequest) (*corev1.AddLegalHoldNoticeResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	hold, err := parseID(req.GetHoldId(), "hold_id")
	if err != nil {
		return nil, err
	}
	in := admin.NoticeInput{
		Kind: reverse(legalNoticeKinds, req.GetKind()), Authority: reverse(legalAuthorities, req.GetAuthority()),
		OccurredOn: req.GetOccurredOn(), Reference: req.GetReference(),
	}
	if err := s.app.AddLegalHoldNotice(ctx, c, hold, in, req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.AddLegalHoldNoticeResponse{}, nil
}
