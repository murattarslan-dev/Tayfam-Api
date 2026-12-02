package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
)

// --- Delil dondurma (issue #378; ADR-0012, ADR-0049; proje dokümanı
// 06-moderasyon §5) ---
//
// Holds are placed from a report's page or a tayfa's page and managed on
// /delil. A redirect carries a fixed code only (noticeText, errorText); a
// notice's reference is never put in a URL.

// maxReferenceInput bounds the reference field before core checks it (100
// characters).
const maxReferenceInput = 400

// Form values of the legal hold forms.
var (
	holdCategories = map[string]corev1.LegalHoldCategory{
		"cocuk-guvenligi": corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CHILD_SAFETY,
		"siddet":          corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_VIOLENCE,
		"suc":             corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CRIME,
		"makam-talebi":    corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_AUTHORITY_REQUEST,
		"diger":           corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_OTHER,
	}
	noticeKinds = map[string]corev1.LegalNoticeKind{
		"bildirim": corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REPORT,
		"talep":    corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REQUEST,
		"teslim":   corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_DELIVERY,
	}
	noticeAuthorities = map[string]corev1.LegalAuthority{
		"112":         corev1.LegalAuthority_LEGAL_AUTHORITY_EMERGENCY,
		"btk":         corev1.LegalAuthority_LEGAL_AUTHORITY_BTK,
		"savcilik":    corev1.LegalAuthority_LEGAL_AUTHORITY_PROSECUTOR,
		"emniyet":     corev1.LegalAuthority_LEGAL_AUTHORITY_POLICE,
		"jandarma":    corev1.LegalAuthority_LEGAL_AUTHORITY_GENDARMERIE,
		"mahkeme":     corev1.LegalAuthority_LEGAL_AUTHORITY_COURT,
		"diger-kurum": corev1.LegalAuthority_LEGAL_AUTHORITY_OTHER,
	}
)

type legalHoldsData struct {
	Active []holdView
	Ended  []holdView
}

// holdView is a hold with what its forms need.
type holdView struct {
	Hold  *corev1.LegalHold
	CSRF  string
	Today string // the date input's maximum
}

func (h *handlers) legalHoldsPage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := sessionFrom(r.Context()).upstream(r.Context())
	defer cancel()
	resp, err := h.cfg.Core.ListLegalHolds(ctx, &corev1.ListLegalHoldsRequest{})
	if err != nil {
		h.failedPage(w, r, err)
		return
	}
	p := h.newPage(w, r, "delil", "Delil dondurma")
	today := h.cfg.Now().In(panelZone()).Format(time.DateOnly)
	var d legalHoldsData
	for _, x := range resp.GetHolds() {
		v := holdView{Hold: x, CSRF: p.CSRF, Today: today}
		if x.GetEndTime() == nil {
			d.Active = append(d.Active, v)
		} else {
			d.Ended = append(d.Ended, v)
		}
	}
	p.Data = d
	h.render(w, r, http.StatusOK, "legalholds", p)
}

// placeHoldFromReport and placeHoldOnTayfa place a hold; both come back to
// /delil.
func (h *handlers) placeHoldFromReport(w http.ResponseWriter, r *http.Request) {
	h.placeHold(w, r, func(id string) *corev1.PlaceLegalHoldRequest { return &corev1.PlaceLegalHoldRequest{ReportId: id} })
}

func (h *handlers) placeHoldOnTayfa(w http.ResponseWriter, r *http.Request) {
	h.placeHold(w, r, func(id string) *corev1.PlaceLegalHoldRequest { return &corev1.PlaceLegalHoldRequest{TayfaId: id} })
}

func (h *handlers) placeHold(w http.ResponseWriter, r *http.Request, req func(id string) *corev1.PlaceLegalHoldRequest) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/delil"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	category, okCategory := holdCategories[r.PostFormValue("kategori")]
	days, okDays := formDays(r.PostFormValue("gun"), true)
	if !okCategory || !okDays {
		done(w, r, back, "hata", "delil")
		return
	}
	in := req(id)
	in.Category, in.Days, in.Reason = category, days, reason
	ctx, cancel := sessionFrom(r.Context()).upstream(r.Context())
	defer cancel()
	resp, err := h.cfg.Core.PlaceLegalHold(ctx, in)
	if err != nil {
		if _, _, isCheck := checkProblem(err); isCheck {
			done(w, r, back, "hata", "delil")
			return
		}
		h.failed(w, r, back, err)
		return
	}
	notice := "delil-dondu"
	if !resp.GetCreated() {
		notice = "delil-zaten"
	}
	done(w, r, back, "sonuc", notice)
}

func (h *handlers) extendHold(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/delil"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	days, ok := formDays(r.PostFormValue("gun"), false)
	if !ok {
		done(w, r, back, "hata", "delil")
		return
	}
	h.moderationChange(w, r, back, "delil", "delil-uzatildi", func(ctx context.Context) error {
		_, err := h.cfg.Core.ExtendLegalHold(ctx, &corev1.ExtendLegalHoldRequest{HoldId: id, Days: days, Reason: reason})
		return err
	})
}

func (h *handlers) releaseHold(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/delil"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	h.moderationChange(w, r, back, "delil", "delil-kaldirildi", func(ctx context.Context) error {
		_, err := h.cfg.Core.ReleaseLegalHold(ctx, &corev1.ReleaseLegalHoldRequest{HoldId: id, Reason: reason})
		return err
	})
}

func (h *handlers) addHoldNotice(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	const back = "/delil"
	reason, ok := h.change(w, r, back, maxReason)
	if !ok {
		return
	}
	kind, okKind := noticeKinds[r.PostFormValue("tur")]
	authority, okAuthority := noticeAuthorities[r.PostFormValue("kurum")]
	day := r.PostFormValue("tarih")
	_, dayErr := time.Parse(time.DateOnly, day)
	ref := strings.TrimSpace(r.PostFormValue("basvuru"))
	if !okKind || !okAuthority || dayErr != nil || len(ref) > maxReferenceInput || !utf8.ValidString(ref) {
		done(w, r, back, "hata", "makam")
		return
	}
	h.moderationChange(w, r, back, "makam", "makam-kaydedildi", func(ctx context.Context) error {
		_, err := h.cfg.Core.AddLegalHoldNotice(ctx, &corev1.AddLegalHoldNoticeRequest{
			HoldId: id, Kind: kind, Authority: authority, OccurredOn: day, Reference: ref, Reason: reason,
		})
		return err
	})
}

// formDays reads a hold length in days (1–3650); empty means the default
// (0) where allowed.
func formDays(v string, emptyOK bool) (int32, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, emptyOK
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 3650 {
		return 0, false
	}
	return int32(n), true //nolint:gosec // bounded above
}
