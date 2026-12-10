package admin

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	chatv1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/chat/v1"
)

// fakeChat is chat's AdminService.
type fakeChat struct {
	chatv1.AdminServiceClient // unimplemented methods panic
	*calls
	user string
	err  error
}

func (f *fakeChat) SendTestPush(ctx context.Context, in *chatv1.SendTestPushRequest, _ ...grpc.CallOption) (*chatv1.SendTestPushResponse, error) {
	f.add(ctx, "SendTestPush")
	f.user = in.GetUserId()
	if f.err != nil {
		return nil, f.err
	}
	return &chatv1.SendTestPushResponse{Results: []*chatv1.TestPushResult{
		{Platform: "android", TokenType: "fid", TokenPrefix: "abcdef", Outcome: "invalid_token", HttpStatus: 400, ErrorCode: "INVALID_ARGUMENT", ErrorField: "message.fid"},
		{Platform: "ios", TokenType: "registration_token", TokenPrefix: "ghijkl", Outcome: "sent", HttpStatus: 200},
	}}, nil
}

// The user page offers the test push; the result page shows FCM's answer
// per token with the token's prefix only, and the call carries the
// administrator's admin token (T-75).
func TestTestPush(t *testing.T) {
	e := setup(t)
	w := e.do(e.page("/kullanicilar/" + memberID))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `action="/kullanicilar/`+memberID+`/test-push"`) {
		t.Fatalf("kullanıcı sayfasında düğme yok: %d", w.Code)
	}
	e.resetCalls()
	w = e.do(e.form("/kullanicilar/"+memberID+"/test-push", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || e.chat.user != memberID {
		t.Fatalf("test push: %d %q", w.Code, e.chat.user)
	}
	for _, want := range []string{"abcdef…", "geçersiz token", "INVALID_ARGUMENT", "message.fid", "gönderildi", "registration_token", ">200<"} {
		if !strings.Contains(body, want) {
			t.Errorf("sayfada %q yok", want)
		}
	}
	if c := e.chat.calls; len(c.tokens) != 1 || c.tokens[0] != e.adminTok {
		t.Fatalf("admin token'ı iletilmedi: %v", c.tokens)
	}

	// Push not configured: 503; a bad ID never reaches chat.
	e.chat.err = status.Error(codes.Unavailable, "push kapalı")
	if w := e.do(e.form("/kullanicilar/"+memberID+"/test-push", nil)); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("kapalı: %d", w.Code)
	}
	e.resetCalls()
	if w := e.do(e.form("/kullanicilar/bozuk/test-push", nil)); w.Code != http.StatusNotFound || len(e.upstreamCalls()) != 0 {
		t.Fatalf("bozuk kimlik: %d %v", w.Code, e.upstreamCalls())
	}
}
