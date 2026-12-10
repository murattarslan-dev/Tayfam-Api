package grpc

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	chatv1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/chat/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/push"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

type fakeAdminCheck struct {
	err   error
	calls int
}

func (f *fakeAdminCheck) Check(context.Context) error {
	f.calls++
	return f.err
}

type fakeTestPush struct {
	user    id.ID
	results []push.TestResult
	err     error
	calls   int
}

func (f *fakeTestPush) SendTest(_ context.Context, u id.ID) ([]push.TestResult, error) {
	f.calls++
	f.user = u
	return f.results, f.err
}

// adminConn serves AdminService behind a guard like chat's and returns a
// client with an app token's context and one with an admin token's.
func adminConn(t *testing.T, check AdminChecker, p TestPusher) (chatv1.AdminServiceClient, context.Context, context.Context) {
	t.Helper()
	key, err := auth.ParseSigningKey("k1", base64.StdEncoding.EncodeToString(make([]byte, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	keys := auth.StaticKeys{"k1": key.Public().Key}
	uv, err := auth.NewVerifier(auth.VerifierConfig{Keys: keys, Issuer: "tayfam-identity", Audience: "tayfam-api"})
	if err != nil {
		t.Fatal(err)
	}
	av, err := auth.NewAdminVerifier(auth.AdminVerifierConfig{Keys: keys, Issuer: "tayfam-identity"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := auth.NewGuard(uv).WithAdmin(auth.AdminPolicy{Verifier: av, Services: []string{AdminServiceName}})
	if err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(g.ServerOptions()...)
	chatv1.RegisterAdminServiceServer(srv, NewAdminServer(check, p, slog.New(slog.NewJSONHandler(io.Discard, nil))))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	signer, err := auth.NewSigner(auth.SignerConfig{Key: key, Issuer: "tayfam-identity", Audience: "tayfam-api", TTL: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	user, session := id.New().String(), id.New().String()
	appTok, _, err := signer.Issue(user, session)
	if err != nil {
		t.Fatal(err)
	}
	as, err := auth.NewAdminSigner(auth.AdminSignerConfig{Key: key, Issuer: "tayfam-identity"})
	if err != nil {
		t.Fatal(err)
	}
	adminTok, _, err := as.Issue(user, session, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return chatv1.NewAdminServiceClient(conn), auth.WithToken(context.Background(), appTok), auth.WithToken(context.Background(), adminTok)
}

// Only a confirmed platform administrator's admin token reaches the test
// push; results carry the token prefix only (T-75).
func TestAdminSendTestPush(t *testing.T) {
	check := &fakeAdminCheck{}
	p := &fakeTestPush{results: []push.TestResult{
		{Platform: push.PlatformAndroid, TokenType: push.TokenTypeFID, TokenPrefix: "abcdef", Outcome: "invalid_token", Status: 400, Code: "INVALID_ARGUMENT", Field: "message.fid"},
		{Platform: push.PlatformIOS, TokenType: push.TokenTypeRegistration, TokenPrefix: "ghijkl", Outcome: push.TestSent, Status: 200},
	}}
	c, appCtx, adminCtx := adminConn(t, check, p)
	target := id.New()

	// An app token is refused by the guard before anything runs.
	if _, err := c.SendTestPush(appCtx, &chatv1.SendTestPushRequest{UserId: target.String()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("uygulama token'ı: %v", err)
	}
	if _, err := c.SendTestPush(context.Background(), &chatv1.SendTestPushRequest{UserId: target.String()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("token'sız: %v", err)
	}
	if check.calls != 0 || p.calls != 0 {
		t.Fatalf("yetkisiz çağrı ilerledi: %d %d", check.calls, p.calls)
	}

	// identity no longer confirms the administrator.
	check.err = apperr.ErrNotPlatformAdmin
	if _, err := c.SendTestPush(adminCtx, &chatv1.SendTestPushRequest{UserId: target.String()}); status.Code(err) != codes.Unauthenticated || p.calls != 0 {
		t.Fatalf("yönetici değil: %v", err)
	}
	check.err = nil

	if _, err := c.SendTestPush(adminCtx, &chatv1.SendTestPushRequest{UserId: "x"}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("bozuk kimlik: %v", err)
	}
	resp, err := c.SendTestPush(adminCtx, &chatv1.SendTestPushRequest{UserId: target.String()})
	if err != nil {
		t.Fatal(err)
	}
	rs := resp.GetResults()
	if p.user != target || len(rs) != 2 ||
		rs[0].GetTokenPrefix() != "abcdef" || rs[0].GetHttpStatus() != 400 || rs[0].GetErrorCode() != "INVALID_ARGUMENT" ||
		rs[0].GetErrorField() != "message.fid" || rs[0].GetOutcome() != "invalid_token" || rs[0].GetTokenType() != push.TokenTypeFID ||
		rs[1].GetPlatform() != push.PlatformIOS || rs[1].GetHttpStatus() != 200 || rs[1].GetOutcome() != push.TestSent {
		t.Fatalf("sonuç = %v", rs)
	}

	// Push not configured.
	p.err = apperr.ErrPushDisabled
	if _, err := c.SendTestPush(adminCtx, &chatv1.SendTestPushRequest{UserId: target.String()}); status.Code(err) != codes.Unavailable {
		t.Fatalf("push kapalı: %v", err)
	}
}
