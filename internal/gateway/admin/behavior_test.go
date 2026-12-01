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

func (f *fakeCore) ListBehaviorFlags(ctx context.Context, _ *corev1.ListBehaviorFlagsRequest, _ ...grpc.CallOption) (*corev1.ListBehaviorFlagsResponse, error) {
	f.add(ctx, "ListBehaviorFlags")
	return &corev1.ListBehaviorFlagsResponse{Flags: []*corev1.BehaviorFlag{
		{
			FlagId: termID, TayfaId: tayfaID, TayfaName: f.tayfaName, ActiveMembers: 14, AdminBlockers: 3, Departures: 5,
			Signals:    []corev1.BehaviorSignal{corev1.BehaviorSignal_BEHAVIOR_SIGNAL_DEPARTURES},
			CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
		},
		{
			FlagId: tayfaID, UserId: memberID, UserDisplayName: "Deniz", DmLimitDays: 4,
			Signals:    []corev1.BehaviorSignal{corev1.BehaviorSignal_BEHAVIOR_SIGNAL_DM_REQUESTS},
			CreateTime: timestamppb.Now(), UpdateTime: timestamppb.Now(),
		},
	}}, f.err["ListBehaviorFlags"]
}

func (f *fakeCore) DecideBehaviorFlag(ctx context.Context, in *corev1.DecideBehaviorFlagRequest, _ ...grpc.CallOption) (*corev1.DecideBehaviorFlagResponse, error) {
	if _, err := f.catalogSave(ctx, "DecideBehaviorFlag", in); err != nil {
		return nil, err
	}
	return &corev1.DecideBehaviorFlagResponse{}, nil
}

// TestBehaviorPage (T-15): the page shows the tayfa and user flags with
// their signals and counts; the decision form sends the chosen decision.
func TestBehaviorPage(t *testing.T) {
	e := setup(t)
	w := e.do(e.page("/davranis"))
	if w.Code != http.StatusOK {
		t.Fatalf("sayfa: %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{"Davranış sinyalleri", "Toplu çıkış / yönetici engeli", "Yabancılara toplu mesaj isteği",
		"/kullanicilar/" + memberID, "Deniz", "Yöneticiyi engelleyen", "İstek sınırına ulaşılan gün"} {
		if !strings.Contains(body, want) {
			t.Errorf("sayfada %q yok", want)
		}
	}

	w = e.do(e.form("/davranis/isaretler/"+termID+"/karar", url.Values{"karar": {"islem-yapildi"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/davranis?sonuc=isaret-kapandi" {
		t.Fatalf("karar: %d %s", w.Code, loc)
	}
	if req := e.core.catalogReq.(*corev1.DecideBehaviorFlagRequest); req.GetFlagId() != termID ||
		req.GetDecision() != corev1.ModerationDecision_MODERATION_DECISION_ACTIONED || req.GetReason() != goodReason {
		t.Fatalf("istek = %v", req)
	}
	e.core.err["DecideBehaviorFlag"] = problemErr("flag_id", "açık işaret yok")
	w = e.do(e.form("/davranis/isaretler/"+termID+"/karar", url.Values{"karar": {"sorun-yok"}, "gerekce": {goodReason}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/davranis?hata=isaret" {
		t.Fatalf("kapalı işaret: %d %s", w.Code, loc)
	}
	e.resetCalls()
	if w := e.do(e.form("/davranis/isaretler/"+termID+"/karar", url.Values{"karar": {"belki"}, "gerekce": {goodReason}})); w.Code != http.StatusSeeOther ||
		len(e.upstreamCalls()) != 0 {
		t.Fatalf("geçersiz karar: %d %v", w.Code, e.upstreamCalls())
	}
	if actionLabel("moderation.signal_cleared") == "moderation.signal_cleared" {
		t.Fatal("davranış işaretinin işlem adı yok")
	}
}
