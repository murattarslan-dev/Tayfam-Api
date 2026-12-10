package grpc

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	chatv1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/chat/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/push"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// AdminServiceName is the gRPC service whose methods accept only admin
// tokens (auth.AdminPolicy; T-75).
const AdminServiceName = "tayfam.chat.v1.AdminService"

// AdminChecker confirms with identity that the admin token's user is still
// a platform administrator (platformadmin.Checker).
type AdminChecker interface {
	Check(ctx context.Context) error
}

// TestPusher is what AdminServer needs from push.Service.
type TestPusher interface {
	SendTest(ctx context.Context, user id.ID) ([]push.TestResult, error)
}

// AdminServer implements chatv1.AdminServiceServer.
type AdminServer struct {
	chatv1.UnimplementedAdminServiceServer
	check AdminChecker
	push  TestPusher
	log   *slog.Logger
}

// NewAdminServer returns an AdminServer.
func NewAdminServer(check AdminChecker, p TestPusher, log *slog.Logger) *AdminServer {
	return &AdminServer{check: check, push: p, log: log}
}

// admin refuses a call without a verified admin token (auth.Guard admin
// path) or whose user identity no longer calls a platform administrator.
func (s *AdminServer) admin(ctx context.Context) error {
	if _, ok := auth.AdminCallerFrom(ctx); !ok {
		return status.Error(codes.Unauthenticated, msgUnauthenticated)
	}
	if err := s.check.Check(ctx); err != nil {
		return errorStatus(ctx, s.log, err)
	}
	return nil
}

// SendTestPush implements chatv1.AdminServiceServer.
func (s *AdminServer) SendTestPush(ctx context.Context, req *chatv1.SendTestPushRequest) (*chatv1.SendTestPushResponse, error) {
	if err := s.admin(ctx); err != nil {
		return nil, err
	}
	u, ok := id.Parse(req.GetUserId())
	if !ok {
		return nil, validation("user_id")
	}
	rs, err := s.push.SendTest(ctx, u)
	if err != nil {
		return nil, errorStatus(ctx, s.log, err)
	}
	out := &chatv1.SendTestPushResponse{Results: make([]*chatv1.TestPushResult, len(rs))}
	for i, r := range rs {
		out.Results[i] = &chatv1.TestPushResult{
			Platform: r.Platform, TokenType: r.TokenType, TokenPrefix: r.TokenPrefix, Outcome: r.Outcome,
			HttpStatus: int32(min(max(r.Status, 0), 999)), // #nosec G115 -- bounded
			ErrorCode:  r.Code, ErrorField: r.Field,
		}
	}
	return out, nil
}
