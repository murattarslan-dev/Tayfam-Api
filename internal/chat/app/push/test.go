package push

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// TypeTest is the type of the platform panel's test push (T-75). It is not
// a notification type: nothing is stored or queued for it. Clients that do
// not know it open the notifications tab on tap.
const TypeTest = "test"

// testTTL: a test push nobody received within ten minutes is useless.
const testTTL = 10 * time.Minute

// tokenPrefix is how much of a token the panel sees, to tell devices
// apart.
const tokenPrefix = 6

// TestSent is the outcome of a token FCM accepted the test push for.
const TestSent = "sent"

// TestResult is FCM's answer for one token of a test push. It never holds
// the token: only its first six characters.
type TestResult struct {
	Platform, TokenType, TokenPrefix string
	// Outcome is TestSent or the ErrorKind's String (invalid_token,
	// rejected, transient).
	Outcome string
	// Status is FCM's HTTP status: 200 when sent, 0 without an answer.
	Status      int
	Code, Field string
}

// SendTest sends one contentless test push to each token of user and
// reports FCM's answer per token (T-75). Unlike the worker it skips no one
// (online, muted) and deletes nothing: a token FCM calls invalid stays
// until the worker's next send. The caller must be a confirmed platform
// administrator; the transport checks that. The log line carries counts
// only, never the user or a token.
func (s *Service) SendTest(ctx context.Context, user id.ID) ([]TestResult, error) {
	if s.cfg.Sender == nil {
		return nil, apperr.ErrPushDisabled
	}
	tokens, err := store.New(s.cfg.Pool).ListUserPushTokens(ctx, store.ListUserPushTokensParams{UserID: user.PG(), N: MaxTokensPerUser})
	if err != nil {
		return nil, fmt.Errorf("push token'ları: %w", err)
	}
	ref := id.New().String()
	base := Message{
		TitleKey: "push_" + TypeTest + "_title",
		BodyKey:  "push_" + TypeTest + "_body",
		Data: map[string]string{
			"notification_id": ref, "type": TypeTest, "target_type": TypeTest, "target_id": ref,
		},
		Group: ref, Channel: ChannelGeneral, High: true, TTL: testTTL,
	}
	out := make([]TestResult, 0, len(tokens))
	var o Outcome
	for _, t := range tokens {
		m := base
		m.Data = maps.Clone(base.Data)
		m.Token, m.TokenType, m.Platform = t.Token, t.TokenType, t.Platform
		o.target(t)
		r := TestResult{Platform: t.Platform, TokenType: t.TokenType, TokenPrefix: prefix(t.Token)}
		sctx, cancel := context.WithTimeout(ctx, sendTimeout)
		err := s.cfg.Sender.Send(sctx, m)
		cancel()
		switch {
		case err == nil:
			r.Outcome, r.Status = TestSent, http.StatusOK
			o.Sent++
		case ctx.Err() != nil:
			return nil, ctx.Err()
		default:
			se := classified(err)
			r.Outcome, r.Status, r.Code, r.Field = se.Kind.String(), se.Status, se.Code, se.Field
			o.Failed++
			o.Errors = append(o.Errors, TokenError{
				Platform: t.Platform, TokenType: t.TokenType, Kind: r.Outcome, Status: se.Status, Code: se.Code, Field: se.Field,
			})
		}
		out = append(out, r)
	}
	attrs := []slog.Attr{slog.Int("gonderilen", o.Sent), slog.Int("basarisiz", o.Failed)}
	if len(o.Targets) > 0 {
		attrs = append(attrs, slog.Any("hedefler", o.Targets))
	}
	if len(o.Errors) > 0 {
		attrs = append(attrs, slog.Any("hatalar", o.Errors))
	}
	s.cfg.Log.LogAttrs(ctx, slog.LevelInfo, "test push", attrs...)
	return out, nil
}

func prefix(token string) string {
	if len(token) <= tokenPrefix {
		return token[:len(token)/2]
	}
	return token[:tokenPrefix]
}
