// Package chatevents applies chat's events in core (ChatEventService,
// proto/tayfam/core/v1/chat_events.proto; ADR-0002, ADR-0031). chat's
// outbox relay delivers them with chat's service token (ADR-0013); only
// the tayfam-chat ServiceAccount reaches this code.
//
// chat.media_released: a message no longer holds its photo or attachment,
// so core deletes the upload if it is still attached to that message.
//
// chat.requests_counted: a user opened many direct message requests within
// chat's window, so core opens or updates the user's behavior flag (T-15,
// ADR-0048; package signals).
//
// Applying an event again changes nothing that matters, so no consumer
// bookkeeping is needed and the order of events does not matter.
package chatevents

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/media"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/signals"
	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// MediaReleased is chat's chat.media_released event.
type MediaReleased struct {
	Upload, Message id.ID
}

// Service applies chat's events.
type Service struct {
	q *store.Queries
}

// New returns a Service.
func New(pool *pgxpool.Pool) (*Service, error) {
	if pool == nil {
		return nil, errors.New("chatevents: eksik yapılandırma")
	}
	return &Service{q: store.New(pool)}, nil
}

// MediaReleased applies one chat.media_released event.
func (s *Service) MediaReleased(ctx context.Context, e MediaReleased) error {
	return media.MessageMediaReleased(ctx, s.q, e.Upload, e.Message)
}

// RequestsCounted applies one chat.requests_counted event.
func (s *Service) RequestsCounted(ctx context.Context, r signals.Requests) error {
	return signals.ApplyRequests(ctx, s.q, r, time.Now())
}
