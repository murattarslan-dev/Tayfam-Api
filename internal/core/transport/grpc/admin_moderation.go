package grpc

import (
	"context"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/admin"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/moderation"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Metadata term check on the platform panel (issue #372; ADR-0047). The app
// layer (package admin) checks everything; this file only converts. An
// enum value this version does not know becomes an empty string, which the
// checks refuse with the field's problem (catalogError).

var moderationMatches = map[string]corev1.ModerationMatch{
	moderation.MatchWord:     corev1.ModerationMatch_MODERATION_MATCH_WORD,
	moderation.MatchContains: corev1.ModerationMatch_MODERATION_MATCH_CONTAINS,
}

var moderationCategories = map[string]corev1.ModerationCategory{
	moderation.CategoryGambling: corev1.ModerationCategory_MODERATION_CATEGORY_GAMBLING,
	moderation.CategoryDrugs:    corev1.ModerationCategory_MODERATION_CATEGORY_DRUGS,
	moderation.CategorySexual:   corev1.ModerationCategory_MODERATION_CATEGORY_SEXUAL,
	moderation.CategoryWeapons:  corev1.ModerationCategory_MODERATION_CATEGORY_WEAPONS,
	moderation.CategoryOther:    corev1.ModerationCategory_MODERATION_CATEGORY_OTHER,
}

var moderationTargetTypes = map[string]corev1.ModerationTargetType{
	moderation.TargetTayfa:           corev1.ModerationTargetType_MODERATION_TARGET_TYPE_TAYFA,
	moderation.TargetEvent:           corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT,
	moderation.TargetQuestion:        corev1.ModerationTargetType_MODERATION_TARGET_TYPE_QUESTION,
	moderation.TargetAnswer:          corev1.ModerationTargetType_MODERATION_TARGET_TYPE_ANSWER,
	moderation.TargetLibraryItem:     corev1.ModerationTargetType_MODERATION_TARGET_TYPE_LIBRARY_ITEM,
	moderation.TargetMaterial:        corev1.ModerationTargetType_MODERATION_TARGET_TYPE_MATERIAL,
	moderation.TargetGarageVehicle:   corev1.ModerationTargetType_MODERATION_TARGET_TYPE_GARAGE_VEHICLE,
	moderation.TargetEventGuest:      corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT_GUEST,
	moderation.TargetEventVoteOption: corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT_VOTE_OPTION,
	moderation.TargetEventQuestion:   corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT_QUESTION,
	moderation.TargetDailyItem:       corev1.ModerationTargetType_MODERATION_TARGET_TYPE_DAILY_ITEM,
	moderation.TargetHomeCountdown:   corev1.ModerationTargetType_MODERATION_TARGET_TYPE_HOME_COUNTDOWN,
	moderation.TargetPoll:            corev1.ModerationTargetType_MODERATION_TARGET_TYPE_POLL,
	moderation.TargetTag:             corev1.ModerationTargetType_MODERATION_TARGET_TYPE_TAG,
}

var moderationDecisions = map[string]corev1.ModerationDecision{
	admin.FlagCleared:  corev1.ModerationDecision_MODERATION_DECISION_CLEARED,
	admin.FlagActioned: corev1.ModerationDecision_MODERATION_DECISION_ACTIONED,
}

// ListModerationTerms implements corev1.AdminServiceServer.
func (s *AdminServer) ListModerationTerms(ctx context.Context, _ *corev1.ListModerationTermsRequest) (*corev1.ListModerationTermsResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	terms, err := s.app.ListModerationTerms(ctx, c)
	if err != nil {
		return nil, errorStatus(ctx, s.log, err)
	}
	out := &corev1.ListModerationTermsResponse{Terms: make([]*corev1.ModerationTerm, 0, len(terms))}
	for _, t := range terms {
		out.Terms = append(out.Terms, &corev1.ModerationTerm{
			TermId: t.ID.String(), Term: t.Term, Match: moderationMatches[t.Match],
			Category: moderationCategories[t.Category], CreateTime: tsOrNil(t.CreatedAt),
		})
	}
	return out, nil
}

// AddModerationTerm implements corev1.AdminServiceServer.
func (s *AdminServer) AddModerationTerm(ctx context.Context, req *corev1.AddModerationTermRequest) (*corev1.AddModerationTermResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	match := reverse(moderationMatches, req.GetMatch())
	category := reverse(moderationCategories, req.GetCategory())
	if err := s.app.AddModerationTerm(ctx, c, req.GetTerm(), match, category, req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.AddModerationTermResponse{}, nil
}

// RemoveModerationTerm implements corev1.AdminServiceServer.
func (s *AdminServer) RemoveModerationTerm(ctx context.Context, req *corev1.RemoveModerationTermRequest) (*corev1.RemoveModerationTermResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	term, err := parseID(req.GetTermId(), "term_id")
	if err != nil {
		return nil, err
	}
	if err := s.app.RemoveModerationTerm(ctx, c, term, req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.RemoveModerationTermResponse{}, nil
}

// ListModerationFlags implements corev1.AdminServiceServer.
func (s *AdminServer) ListModerationFlags(ctx context.Context, _ *corev1.ListModerationFlagsRequest) (*corev1.ListModerationFlagsResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	flags, err := s.app.ListModerationFlags(ctx, c)
	if err != nil {
		return nil, errorStatus(ctx, s.log, err)
	}
	out := &corev1.ListModerationFlagsResponse{Flags: make([]*corev1.ModerationFlag, 0, len(flags))}
	for _, f := range flags {
		pb := &corev1.ModerationFlag{
			FlagId: f.ID.String(), TargetType: moderationTargetTypes[f.TargetType], TargetId: f.TargetID.String(),
			TargetDeleted: f.TargetDeleted,
			CreateTime:    tsOrNil(f.CreatedAt), UpdateTime: tsOrNil(f.UpdatedAt),
			TayfaName: f.TayfaName, TayfaDescription: f.TayfaDescription,
			TayfaDeleted: f.TayfaDeleted, TayfaSuspended: f.TayfaSuspended,
			EventTitle: f.EventTitle, EventDescription: f.EventDescription, EventDeleted: f.EventDeleted,
			MatchedTerms: f.MatchedTerms,
		}
		if f.TayfaID != (id.ID{}) {
			pb.TayfaId = f.TayfaID.String()
		}
		if f.EventID != (id.ID{}) {
			pb.EventId = f.EventID.String()
		}
		if f.OwnerID != (id.ID{}) {
			pb.UserId = f.OwnerID.String()
		}
		for _, t := range f.Texts {
			pb.Texts = append(pb.Texts, &corev1.ModerationText{Field: t.Field, Text: t.Text})
		}
		for _, cat := range f.Categories {
			pb.Categories = append(pb.Categories, moderationCategories[cat])
		}
		out.Flags = append(out.Flags, pb)
	}
	return out, nil
}

// DecideModerationFlag implements corev1.AdminServiceServer.
func (s *AdminServer) DecideModerationFlag(ctx context.Context, req *corev1.DecideModerationFlagRequest) (*corev1.DecideModerationFlagResponse, error) {
	c, err := s.claims(ctx)
	if err != nil {
		return nil, err
	}
	flag, err := parseID(req.GetFlagId(), "flag_id")
	if err != nil {
		return nil, err
	}
	decision := reverse(moderationDecisions, req.GetDecision())
	if err := s.app.DecideModerationFlag(ctx, c, flag, decision, req.GetReason()); err != nil {
		return nil, s.catalogError(ctx, err)
	}
	return &corev1.DecideModerationFlagResponse{}, nil
}
