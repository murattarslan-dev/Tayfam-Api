// Package platformadmin asks identity whether the caller of chat's
// AdminService is still a platform administrator (T-75; the same check as
// core's identityadmin.Checker, ADR-0008). platform_admins is identity's
// table; chat keeps no copy of it.
package platformadmin

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	identityv1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/identity/v1"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/apperr"
)

const callTimeout = 5 * time.Second

// AdminClient is the part of identity's AdminAuthService chat uses.
type AdminClient interface {
	GetAdmin(ctx context.Context, in *identityv1.GetAdminRequest, opts ...grpc.CallOption) (*identityv1.GetAdminResponse, error)
}

// Checker confirms platform administrators. Its client must forward the
// caller's own admin token (auth.ForwardToken).
type Checker struct {
	client AdminClient
}

// NewChecker returns a Checker.
func NewChecker(c AdminClient) *Checker { return &Checker{client: c} }

// Check returns nil when identity confirms the admin token's user is a
// platform administrator, apperr.ErrNotPlatformAdmin when it does not and
// apperr.ErrUnavailable when it cannot answer.
func (c *Checker) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := c.client.GetAdmin(ctx, &identityv1.GetAdminRequest{})
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.Unauthenticated, codes.PermissionDenied:
		return apperr.ErrNotPlatformAdmin
	default:
		return fmt.Errorf("%w: identity: %w", apperr.ErrUnavailable, err)
	}
}
