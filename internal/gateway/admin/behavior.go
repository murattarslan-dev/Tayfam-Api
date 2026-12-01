package admin

import (
	"context"
	"net/http"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
)

// --- Davranış sinyalleri (T-15; ADR-0012, ADR-0048) ---
//
// The queue of behavior flags: counts only, never content. The decision
// form is the term check's (flagDecisions, moderationChange).

type behaviorData struct {
	Flags []*corev1.BehaviorFlag
}

func (h *handlers) behaviorPage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := sessionFrom(r.Context()).upstream(r.Context())
	defer cancel()
	flags, err := h.cfg.Core.ListBehaviorFlags(ctx, &corev1.ListBehaviorFlagsRequest{})
	if err != nil {
		h.failedPage(w, r, err)
		return
	}
	p := h.newPage(w, r, "davranis", "Davranış sinyalleri")
	p.Data = behaviorData{Flags: flags.GetFlags()}
	h.render(w, r, http.StatusOK, "behavior", p)
}

func (h *handlers) decideBehaviorFlag(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/davranis"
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
		_, err := h.cfg.Core.DecideBehaviorFlag(ctx, &corev1.DecideBehaviorFlagRequest{FlagId: id, Decision: decision, Reason: reason})
		return err
	})
}
