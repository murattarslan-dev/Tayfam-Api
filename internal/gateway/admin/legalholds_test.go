package admin

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
)

const holdID = "0190c0de-0000-7000-8000-0000000000d1"

func (f *fakeCore) ListLegalHolds(ctx context.Context, _ *corev1.ListLegalHoldsRequest, _ ...grpc.CallOption) (*corev1.ListLegalHoldsResponse, error) {
	f.add(ctx, "ListLegalHolds")
	return &corev1.ListLegalHoldsResponse{Holds: []*corev1.LegalHold{
		{
			HoldId: holdID, TargetType: corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT_PHOTO, TargetId: termID,
			TayfaId: tayfaID, TayfaName: f.tayfaName, ReportId: reportID,
			Category:   corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CHILD_SAFETY,
			Source:     corev1.LegalHoldSource_LEGAL_HOLD_SOURCE_REPORT,
			CreateTime: timestamppb.Now(), ExpireTime: timestamppb.Now(),
			Notices: []*corev1.LegalHoldNotice{{
				NoticeId: termID, Kind: corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REPORT,
				Authority: corev1.LegalAuthority_LEGAL_AUTHORITY_BTK, OccurredOn: "2026-11-30", Reference: "IHBAR-2026-17",
			}},
		},
		{
			HoldId: termID, TargetType: corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_REPORT, TargetId: reportID, ReportId: reportID,
			Category: corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_OTHER, Source: corev1.LegalHoldSource_LEGAL_HOLD_SOURCE_PANEL,
			CreateTime: timestamppb.Now(), ExpireTime: timestamppb.Now(), EndTime: timestamppb.Now(),
			End: corev1.LegalHoldEnd_LEGAL_HOLD_END_EXPIRED,
		},
	}}, f.err["ListLegalHolds"]
}

func (f *fakeCore) PlaceLegalHold(ctx context.Context, in *corev1.PlaceLegalHoldRequest, _ ...grpc.CallOption) (*corev1.PlaceLegalHoldResponse, error) {
	if _, err := f.catalogSave(ctx, "PlaceLegalHold", in); err != nil {
		return nil, err
	}
	return &corev1.PlaceLegalHoldResponse{HoldId: holdID, Created: in.GetTayfaId() == ""}, nil
}

func (f *fakeCore) ExtendLegalHold(ctx context.Context, in *corev1.ExtendLegalHoldRequest, _ ...grpc.CallOption) (*corev1.ExtendLegalHoldResponse, error) {
	if _, err := f.catalogSave(ctx, "ExtendLegalHold", in); err != nil {
		return nil, err
	}
	return &corev1.ExtendLegalHoldResponse{}, nil
}

func (f *fakeCore) ReleaseLegalHold(ctx context.Context, in *corev1.ReleaseLegalHoldRequest, _ ...grpc.CallOption) (*corev1.ReleaseLegalHoldResponse, error) {
	if _, err := f.catalogSave(ctx, "ReleaseLegalHold", in); err != nil {
		return nil, err
	}
	return &corev1.ReleaseLegalHoldResponse{}, nil
}

func (f *fakeCore) AddLegalHoldNotice(ctx context.Context, in *corev1.AddLegalHoldNoticeRequest, _ ...grpc.CallOption) (*corev1.AddLegalHoldNoticeResponse, error) {
	if _, err := f.catalogSave(ctx, "AddLegalHoldNotice", in); err != nil {
		return nil, err
	}
	return &corev1.AddLegalHoldNoticeResponse{}, nil
}

// TestLegalHoldPage (issue #378): the page lists active and ended holds
// with their notices; the forms send the chosen enums; invalid input never
// reaches core; core's check comes back as a fixed code.
func TestLegalHoldPage(t *testing.T) {
	e := setup(t)
	w := e.do(e.page("/delil"))
	if w.Code != http.StatusOK {
		t.Fatalf("sayfa: %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		"Delil dondurma", "Albüm fotoğrafı", "Çocuk/genç güvenliği", "Şikâyetle kendiliğinden",
		"BTK (İhbar Web / Alo 141)", "IHBAR-2026-17", "Süresi doldu", "/delil/bekletmeler/" + holdID + "/kaldir",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("sayfada %q yok", want)
		}
	}
	// An ended hold has no extend or release form.
	if strings.Contains(body, "/delil/bekletmeler/"+termID+"/kaldir") {
		t.Error("biten bekletmenin kaldırma formu var")
	}

	// The report's and the tayfa's pages carry the hold form.
	for path, action := range map[string]string{"/sikayetler/" + reportID: "/delil/sikayet/" + reportID, "/tayfalar/" + tayfaID: "/delil/tayfa/" + tayfaID} {
		if w := e.do(e.page(path)); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `action="`+action+`"`) {
			t.Errorf("%s: %d, dondurma formu yok", path, w.Code)
		}
	}

	w = e.do(e.form("/delil/sikayet/"+reportID, url.Values{"kategori": {"suc"}, "gun": {""}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/delil?sonuc=delil-dondu" {
		t.Fatalf("şikâyetten dondurma: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.PlaceLegalHoldRequest); req.GetReportId() != reportID || req.GetTayfaId() != "" ||
		req.GetCategory() != corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CRIME || req.GetDays() != 0 || req.GetReason() != goodReason {
		t.Fatalf("istek = %v", req)
	}
	w = e.do(e.form("/delil/tayfa/"+tayfaID, url.Values{"kategori": {"makam-talebi"}, "gun": {"730"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/delil?sonuc=delil-zaten" {
		t.Fatalf("tayfa dondurma: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.PlaceLegalHoldRequest); req.GetTayfaId() != tayfaID || req.GetDays() != 730 {
		t.Fatalf("istek = %v", req)
	}

	w = e.do(e.form("/delil/bekletmeler/"+holdID+"/uzat", url.Values{"gun": {"90"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/delil?sonuc=delil-uzatildi" {
		t.Fatalf("uzatma: %d %s", w.Code, loc)
	}
	w = e.do(e.form("/delil/bekletmeler/"+holdID+"/kaldir", url.Values{"gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/delil?sonuc=delil-kaldirildi" {
		t.Fatalf("kaldırma: %d %s", w.Code, loc)
	}
	w = e.do(e.form("/delil/bekletmeler/"+holdID+"/kayit", url.Values{
		"tur": {"talep"}, "kurum": {"savcilik"}, "tarih": {"2026-11-30"}, "basvuru": {" 2026/123 "}, "gerekce": {goodReason},
	}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/delil?sonuc=makam-kaydedildi" {
		t.Fatalf("makam kaydı: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.AddLegalHoldNoticeRequest); req.GetKind() != corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REQUEST ||
		req.GetAuthority() != corev1.LegalAuthority_LEGAL_AUTHORITY_PROSECUTOR || req.GetOccurredOn() != "2026-11-30" ||
		req.GetReference() != "2026/123" {
		t.Fatalf("istek = %v", req)
	}

	e.core.err["AddLegalHoldNotice"] = problemErr("occurred_on", "tarih geçersiz")
	w = e.do(e.form("/delil/bekletmeler/"+holdID+"/kayit", url.Values{
		"tur": {"bildirim"}, "kurum": {"112"}, "tarih": {"2026-11-30"}, "gerekce": {goodReason},
	}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/delil?hata=makam" {
		t.Fatalf("reddedilen kayıt: %d %s", w.Code, loc)
	}

	e.resetCalls()
	for path, v := range map[string]url.Values{
		"/delil/sikayet/" + reportID:               {"kategori": {"x"}, "gerekce": {goodReason}},
		"/delil/tayfa/" + tayfaID:                  {"kategori": {"diger"}, "gun": {"0"}, "gerekce": {goodReason}},
		"/delil/bekletmeler/" + holdID + "/uzat":   {"gun": {""}, "gerekce": {goodReason}},
		"/delil/bekletmeler/" + holdID + "/kayit":  {"tur": {"bildirim"}, "kurum": {"btk"}, "tarih": {"30.11.2026"}, "gerekce": {goodReason}},
		"/delil/bekletmeler/" + holdID + "/kaldir": {},
	} {
		if w := e.do(e.form(path, v)); w.Code != http.StatusSeeOther || len(e.upstreamCalls()) != 0 {
			t.Fatalf("%s geçersiz alan: %d %v", path, w.Code, e.upstreamCalls())
		}
	}
	if actionLabel("legal_hold.authority_report") == "legal_hold.authority_report" {
		t.Fatal("delil işlemlerinin adı yok")
	}
}

// TestRiskySelectsStartEmpty: the legal hold category and the report
// decision start on an empty choice, so a hold or a decision is never sent
// with an option the admin did not pick; the server rejects the empty value.
func TestRiskySelectsStartEmpty(t *testing.T) {
	e := setup(t)
	pages := map[string][]string{
		"/sikayetler/" + reportID: {`<option value="" selected disabled>Kategori seçin</option>`, `<option value="" selected disabled>Karar seçin</option>`},
		"/tayfalar/" + tayfaID:    {`<option value="" selected disabled>Kategori seçin</option>`},
	}
	for path, wants := range pages {
		w := e.do(e.page(path))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
		for _, want := range wants {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s: %q yok", path, want)
			}
		}
	}
	e.resetCalls()
	for path, v := range map[string]url.Values{
		"/delil/sikayet/" + reportID:         {"kategori": {""}, "gerekce": {goodReason}},
		"/delil/tayfa/" + tayfaID:            {"kategori": {""}, "gerekce": {goodReason}},
		"/sikayetler/" + reportID + "/karar": {"karar": {""}, "gerekce": {goodReason}},
	} {
		e.do(e.form(path, v))
	}
	for _, c := range e.upstreamCalls() {
		if c == "PlaceLegalHold" || c == "DecideReport" {
			t.Errorf("boş seçimle %s çağrıldı", c)
		}
	}
}
