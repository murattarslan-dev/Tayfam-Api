package admin

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
)

// --- Kelime filtresi (issue #372; ADR-0012, ADR-0047) ---
//
// The term list is shown only on this page. A redirect never carries a
// term: it answers with a fixed code (noticeText, errorText).

// maxTermInput bounds the term field before core normalizes it (64
// characters after normalization).
const maxTermInput = 200

// Form values of the term and decision forms.
var (
	termMatches = map[string]corev1.ModerationMatch{
		"kelime": corev1.ModerationMatch_MODERATION_MATCH_WORD,
		"icinde": corev1.ModerationMatch_MODERATION_MATCH_CONTAINS,
	}
	termCategories = map[string]corev1.ModerationCategory{
		"kumar":      corev1.ModerationCategory_MODERATION_CATEGORY_GAMBLING,
		"uyusturucu": corev1.ModerationCategory_MODERATION_CATEGORY_DRUGS,
		"cinsel":     corev1.ModerationCategory_MODERATION_CATEGORY_SEXUAL,
		"silah":      corev1.ModerationCategory_MODERATION_CATEGORY_WEAPONS,
		"diger":      corev1.ModerationCategory_MODERATION_CATEGORY_OTHER,
	}
	flagDecisions = map[string]corev1.ModerationDecision{
		"sorun-yok":     corev1.ModerationDecision_MODERATION_DECISION_CLEARED,
		"islem-yapildi": corev1.ModerationDecision_MODERATION_DECISION_ACTIONED,
	}
)

type moderationData struct {
	Flags []*corev1.ModerationFlag
	Terms []*corev1.ModerationTerm
}

func (h *handlers) moderationPage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := sessionFrom(r.Context()).upstream(r.Context())
	defer cancel()
	flags, err := h.cfg.Core.ListModerationFlags(ctx, &corev1.ListModerationFlagsRequest{})
	if err != nil {
		h.failedPage(w, r, err)
		return
	}
	terms, err := h.cfg.Core.ListModerationTerms(ctx, &corev1.ListModerationTermsRequest{})
	if err != nil {
		h.failedPage(w, r, err)
		return
	}
	p := h.newPage(w, r, "moderasyon", "Kelime filtresi")
	p.Data = moderationData{Flags: flags.GetFlags(), Terms: terms.GetTerms()}
	h.render(w, r, http.StatusOK, "moderation", p)
}

func (h *handlers) addModerationTerm(w http.ResponseWriter, r *http.Request) {
	const back = "/moderasyon"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	term := strings.TrimSpace(r.PostFormValue("terim"))
	match, okMatch := termMatches[r.PostFormValue("eslesme")]
	category, okCategory := termCategories[r.PostFormValue("kategori")]
	if term == "" || len(term) > maxTermInput || !utf8.ValidString(term) || !okMatch || !okCategory {
		done(w, r, back, "hata", "terim")
		return
	}
	h.moderationChange(w, r, back, "terim", "terim-eklendi", func(ctx context.Context) error {
		_, err := h.cfg.Core.AddModerationTerm(ctx, &corev1.AddModerationTermRequest{
			Term: term, Match: match, Category: category, Reason: reason,
		})
		return err
	})
}

func (h *handlers) removeModerationTerm(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/moderasyon"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	h.moderationChange(w, r, back, "terim", "terim-kaldirildi", func(ctx context.Context) error {
		_, err := h.cfg.Core.RemoveModerationTerm(ctx, &corev1.RemoveModerationTermRequest{TermId: id, Reason: reason})
		return err
	})
}

func (h *handlers) decideModerationFlag(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/moderasyon"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	decision, ok := flagDecisions[r.PostFormValue("karar")]
	if !ok {
		done(w, r, back, "hata", "gecersiz")
		return
	}
	h.moderationChange(w, r, back, "isaret", "isaret-kapandi", func(ctx context.Context) error {
		_, err := h.cfg.Core.DecideModerationFlag(ctx, &corev1.DecideModerationFlagRequest{FlagId: id, Decision: decision, Reason: reason})
		return err
	})
}

// moderationChange runs do and returns to back with notice, or with the
// fixed error code problemCode when core refused the input.
func (h *handlers) moderationChange(w http.ResponseWriter, r *http.Request, back, problemCode, notice string, do func(ctx context.Context) error) {
	ctx, cancel := sessionFrom(r.Context()).upstream(r.Context())
	defer cancel()
	if err := do(ctx); err != nil {
		if _, _, isCheck := checkProblem(err); isCheck {
			done(w, r, back, "hata", problemCode)
			return
		}
		h.failed(w, r, back, err)
		return
	}
	done(w, r, back, "sonuc", notice)
}
