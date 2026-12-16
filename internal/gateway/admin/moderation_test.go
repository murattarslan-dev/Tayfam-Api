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

const termID = "0190c0de-0000-7000-8000-0000000000f1"

func (f *fakeCore) ListModerationFlags(ctx context.Context, _ *corev1.ListModerationFlagsRequest, _ ...grpc.CallOption) (*corev1.ListModerationFlagsResponse, error) {
	f.add(ctx, "ListModerationFlags")
	return &corev1.ListModerationFlagsResponse{Flags: []*corev1.ModerationFlag{{
		FlagId: termID, TayfaId: tayfaID, EventId: termID, TayfaName: f.tayfaName,
		EventTitle: "Portakal toplama", Categories: []corev1.ModerationCategory{corev1.ModerationCategory_MODERATION_CATEGORY_GAMBLING},
		MatchedTerms: []string{"portakal"}, CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
		TargetType: corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT, TargetId: termID,
		Texts: []*corev1.ModerationText{{Field: "title", Text: "Portakal toplama"}},
	}, {
		// A garage vehicle: no tayfa, its owner instead (ADR-0047 "Ek:
		// ikinci aşama").
		FlagId: termID, TargetType: corev1.ModerationTargetType_MODERATION_TARGET_TYPE_GARAGE_VEHICLE, TargetId: termID, UserId: tayfaID,
		Categories:   []corev1.ModerationCategory{corev1.ModerationCategory_MODERATION_CATEGORY_OTHER},
		Texts:        []*corev1.ModerationText{{Field: "make", Text: "Anadol"}, {Field: "note", Text: "Portakal rengi araba"}},
		MatchedTerms: []string{"portakal"}, CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
	}, {
		// A tayfa poll's options (T-59).
		FlagId: termID, TayfaId: tayfaID, TayfaName: f.tayfaName, TargetType: corev1.ModerationTargetType_MODERATION_TARGET_TYPE_POLL, TargetId: termID,
		Categories:   []corev1.ModerationCategory{corev1.ModerationCategory_MODERATION_CATEGORY_OTHER},
		Texts:        []*corev1.ModerationText{{Field: "option", Text: "Portakal bahçesi"}, {Field: "option", Text: "Elma bahçesi"}},
		MatchedTerms: []string{"portakal"}, CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
	}, {
		// A purged Soru-Cevap tag (T-59).
		FlagId: termID, TayfaId: tayfaID, TayfaName: f.tayfaName, TargetType: corev1.ModerationTargetType_MODERATION_TARGET_TYPE_TAG,
		TargetId: termID, TargetDeleted: true, CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
	}, {
		// A purged target.
		FlagId: termID, TayfaId: tayfaID, TayfaName: f.tayfaName, TargetType: corev1.ModerationTargetType_MODERATION_TARGET_TYPE_QUESTION,
		TargetId: termID, TargetDeleted: true, CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
	}}}, f.err["ListModerationFlags"]
}

func (f *fakeCore) ListModerationTerms(ctx context.Context, _ *corev1.ListModerationTermsRequest, _ ...grpc.CallOption) (*corev1.ListModerationTermsResponse, error) {
	f.add(ctx, "ListModerationTerms")
	return &corev1.ListModerationTermsResponse{Terms: []*corev1.ModerationTerm{{
		TermId: termID, Term: "portakal", Match: corev1.ModerationMatch_MODERATION_MATCH_CONTAINS,
		Category: corev1.ModerationCategory_MODERATION_CATEGORY_WEAPONS, CreateTime: timestamppb.Now(),
	}}}, f.err["ListModerationTerms"]
}

func (f *fakeCore) AddModerationTerm(ctx context.Context, in *corev1.AddModerationTermRequest, _ ...grpc.CallOption) (*corev1.AddModerationTermResponse, error) {
	if _, err := f.catalogSave(ctx, "AddModerationTerm", in); err != nil {
		return nil, err
	}
	return &corev1.AddModerationTermResponse{}, nil
}

func (f *fakeCore) RemoveModerationTerm(ctx context.Context, in *corev1.RemoveModerationTermRequest, _ ...grpc.CallOption) (*corev1.RemoveModerationTermResponse, error) {
	if _, err := f.catalogSave(ctx, "RemoveModerationTerm", in); err != nil {
		return nil, err
	}
	return &corev1.RemoveModerationTermResponse{}, nil
}

func (f *fakeCore) DecideModerationFlag(ctx context.Context, in *corev1.DecideModerationFlagRequest, _ ...grpc.CallOption) (*corev1.DecideModerationFlagResponse, error) {
	if _, err := f.catalogSave(ctx, "DecideModerationFlag", in); err != nil {
		return nil, err
	}
	return &corev1.DecideModerationFlagResponse{}, nil
}

// TestModerationPage (issue #372): the page shows the queue with the
// target's text and the term list; the forms send the chosen enums; core's
// check comes back as a fixed message that never repeats the term.
func TestModerationPage(t *testing.T) {
	e := setup(t)
	w := e.do(e.page("/moderasyon"))
	body := w.Body.String()
	for _, want := range []string{"Portakal toplama", "Kumar/bahis", "<code>portakal</code>", "İçinde geçen", "Silah", "Kelime filtresi",
		"Garaj aracı", "<dt>Marka</dt><dd>Anadol</dd>", "Portakal rengi araba", `href="/kullanicilar/` + tayfaID + `"`, "Soru", "içerik artık yok",
		"Anket seçenekleri", "<dt>Seçenek</dt><dd>Portakal bahçesi</dd>", "<dt>Seçenek</dt><dd>Elma bahçesi</dd>", "Soru-Cevap etiketi"} {
		if !strings.Contains(body, want) {
			t.Errorf("sayfada %q yok", want)
		}
	}
	if w.Code != http.StatusOK {
		t.Fatalf("sayfa: %d", w.Code)
	}

	w = e.do(e.form("/moderasyon/terim-ekle", url.Values{"terim": {" Portakal "}, "eslesme": {"kelime"}, "kategori": {"uyusturucu"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/moderasyon?sonuc=terim-eklendi" {
		t.Fatalf("ekleme: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.AddModerationTermRequest); req.GetTerm() != "Portakal" ||
		req.GetMatch() != corev1.ModerationMatch_MODERATION_MATCH_WORD ||
		req.GetCategory() != corev1.ModerationCategory_MODERATION_CATEGORY_DRUGS || req.GetReason() != goodReason {
		t.Fatalf("istek = %v", req)
	}

	e.core.err["AddModerationTerm"] = problemErr("term", "terim bu eşleşme türüyle zaten listede")
	w = e.do(e.form("/moderasyon/terim-ekle", url.Values{"terim": {"portakal"}, "eslesme": {"icinde"}, "kategori": {"diger"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/moderasyon?hata=terim" {
		t.Fatalf("tekrar ekleme: %d %s", w.Code, loc)
	}

	e.resetCalls()
	for _, v := range []url.Values{
		{"terim": {""}, "eslesme": {"kelime"}, "kategori": {"diger"}, "gerekce": {goodReason}},
		{"terim": {"portakal"}, "eslesme": {"regex"}, "kategori": {"diger"}, "gerekce": {goodReason}},
		{"terim": {"portakal"}, "eslesme": {"kelime"}, "kategori": {"x"}, "gerekce": {goodReason}},
		{"terim": {"portakal"}, "eslesme": {"kelime"}, "kategori": {"diger"}},
	} {
		if w := e.do(e.form("/moderasyon/terim-ekle", v)); w.Code != http.StatusSeeOther || len(e.upstreamCalls()) != 0 {
			t.Fatalf("eksik ya da geçersiz alan: %d %v", w.Code, e.upstreamCalls())
		}
	}

	w = e.do(e.form("/moderasyon/terimler/"+termID+"/kaldir", url.Values{"gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/moderasyon?sonuc=terim-kaldirildi" {
		t.Fatalf("çıkarma: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.RemoveModerationTermRequest); req.GetTermId() != termID {
		t.Fatalf("istek = %v", req)
	}

	w = e.do(e.form("/moderasyon/isaretler/"+termID+"/karar", url.Values{"karar": {"islem-yapildi"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/moderasyon?sonuc=isaret-kapandi" {
		t.Fatalf("karar: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.DecideModerationFlagRequest); req.GetFlagId() != termID ||
		req.GetDecision() != corev1.ModerationDecision_MODERATION_DECISION_ACTIONED {
		t.Fatalf("istek = %v", req)
	}
	e.resetCalls()
	if w := e.do(e.form("/moderasyon/isaretler/"+termID+"/karar", url.Values{"karar": {"belki"}, "gerekce": {goodReason}})); w.Code != http.StatusSeeOther ||
		len(e.upstreamCalls()) != 0 {
		t.Fatalf("geçersiz karar: %d %v", w.Code, e.upstreamCalls())
	}
	if actionLabel("moderation.term_add") == "moderation.term_add" {
		t.Fatal("kelime filtresi işlemlerinin adı yok")
	}
}
