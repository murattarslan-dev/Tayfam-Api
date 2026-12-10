package push

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/notification"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Sender sends one message (fcm.Client). It returns nil, a *SendError or
// another error, which counts as transient.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// ErrorKind classifies a failed send.
type ErrorKind int

const (
	// Transient: try again later (network, 429, 5xx, expired credential).
	Transient ErrorKind = iota + 1
	// InvalidToken: the token is gone for good; it is removed.
	InvalidToken
	// Rejected: this message will never be accepted; not retried.
	Rejected
)

// SendError is a classified send failure. Code is FCM's error code or a
// short word; Field is the path of the field FCM refused (message.fid,
// message.token, message.android.ttl, …) or empty. Neither ever holds the
// token or any other part of the response body.
type SendError struct {
	Kind       ErrorKind
	Status     int
	Code       string
	Field      string
	RetryAfter time.Duration
}

func (e *SendError) Error() string {
	return fmt.Sprintf("push gönderilemedi: %d %s", e.Status, e.Code)
}

// String names the kind in logs.
func (k ErrorKind) String() string {
	switch k {
	case Transient:
		return "transient"
	case InvalidToken:
		return "invalid_token"
	case Rejected:
		return "rejected"
	}
	return "unknown"
}

// Outcome counts what one job did. It is logged once per job (Drain); it
// holds no token, no user ID and no content.
type Outcome struct {
	Sent, Removed, Failed int
	Skipped               string // why nothing was sent ("" when tried)
	Retry                 bool
	// Targets counts the tokens tried by "<platform>/<token_type>".
	Targets map[string]int
	// Errors are the failed sends, one per token.
	Errors []TokenError
}

// TokenError is one failed send, without the token: what FCM answered and
// what was done (Kind InvalidToken: the token was deleted).
type TokenError struct {
	Platform  string `json:"platform"`
	TokenType string `json:"token_type"`
	Kind      string `json:"sonuc"`
	Status    int    `json:"http"`
	Code      string `json:"kod,omitempty"`
	Field     string `json:"alan,omitempty"`
}

// Result is the outcome as one word: sent, skipped:<reason>, retry or
// failed (tried, nothing delivered, not retried).
func (o Outcome) Result() string {
	switch {
	case o.Skipped != "":
		return "skipped:" + o.Skipped
	case o.Retry:
		return "retry"
	case o.Sent > 0:
		return "sent"
	}
	return "failed"
}

// warn: a token was deleted or a message was refused for good.
func (o Outcome) warn() bool {
	for _, e := range o.Errors {
		if e.Kind != Transient.String() {
			return true
		}
	}
	return false
}

func (o *Outcome) target(t store.ListUserPushTokensRow) {
	if o.Targets == nil {
		o.Targets = map[string]int{}
	}
	o.Targets[t.Platform+"/"+t.TokenType]++
}

// logOutcome writes the job's single log line (T-75): skips and deliveries
// at INFO, deleted tokens and refused messages at WARN. The notification
// ID identifies the job; the recipient is not logged.
func (s *Service) logOutcome(ctx context.Context, j store.ClaimPushJobsRow, o Outcome, err error) {
	attrs := []slog.Attr{
		slog.String("bildirim", uuidOf(j.NotificationID).String()),
		slog.String("tur", j.Type),
		slog.String("sonuc", o.Result()),
		slog.Int("deneme", int(j.Attempts)),
		slog.Int("gonderilen", o.Sent),
		slog.Int("silinen", o.Removed),
		slog.Int("basarisiz", o.Failed),
	}
	if len(o.Targets) > 0 {
		attrs = append(attrs, slog.Any("hedefler", o.Targets))
	}
	if len(o.Errors) > 0 {
		attrs = append(attrs, slog.Any("hatalar", o.Errors))
	}
	level := slog.LevelInfo
	if o.warn() {
		level = slog.LevelWarn
	}
	if err != nil {
		level = slog.LevelWarn
		attrs = append(attrs, slog.String("hata", err.Error()))
	}
	s.cfg.Log.LogAttrs(ctx, level, "push işi", attrs...)
}

// Run sends due pushes until ctx is done. It may run in more than one pod:
// jobs are leased (ADR-0019 item 2).
func (s *Service) Run(ctx context.Context) error {
	if s.cfg.Sender == nil {
		<-ctx.Done()
		return nil
	}
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		for {
			n, err := s.Drain(ctx)
			if err != nil && ctx.Err() == nil {
				s.cfg.Log.WarnContext(ctx, "push işleri alınamadı", slog.String("hata", err.Error()))
			}
			if err != nil || n < batch {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Drain leases one batch of due jobs and processes them, a few at a time.
// It returns how many jobs it leased.
func (s *Service) Drain(ctx context.Context) (int, error) {
	if s.cfg.Sender == nil {
		return 0, nil
	}
	now := s.now()
	jobs, err := store.New(s.cfg.Pool).ClaimPushJobs(ctx, store.ClaimPushJobsParams{
		Now: ts(now), LeaseUntil: ts(now.Add(lease)), N: batch,
	})
	if err != nil {
		return 0, fmt.Errorf("push işleri: %w", err)
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, j := range jobs {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			o, err := s.process(ctx, j)
			if ctx.Err() == nil {
				s.logOutcome(ctx, j, o, err)
			}
		}()
	}
	wg.Wait()
	return len(jobs), nil
}

// process sends one job's push and settles the job: done, or retried later
// for the sessions that failed.
func (s *Service) process(ctx context.Context, j store.ClaimPushJobsRow) (Outcome, error) {
	q := store.New(s.cfg.Pool)
	done := func(o Outcome) (Outcome, error) {
		if err := q.DeletePushJob(ctx, j.NotificationID); err != nil {
			return o, fmt.Errorf("push işi: %w", err)
		}
		return o, nil
	}
	n := note{
		ID: uuidOf(j.NotificationID), User: uuidOf(j.UserID), Type: j.Type, TargetType: j.TargetType,
		Target: uuidOf(j.TargetID), Payload: j.Payload,
	}
	if j.TayfaID.Valid {
		n.Tayfa = uuidOf(j.TayfaID)
	}
	now := s.now()
	switch {
	case j.ReadAt.Valid:
		return done(Outcome{Skipped: "read"})
	case int(j.Attempts) > MaxAttempts:
		return done(Outcome{Skipped: "attempts"})
	case j.QueuedAt.Valid && now.Sub(j.QueuedAt.Time) > MaxAge:
		return done(Outcome{Skipped: "old"})
	case !Alert(n.Type) && s.cfg.Presence.Online(n.User):
		// Delivered live over the connection (ADR-0005). hike_overdue is a
		// safety alert and goes out even then: the app may be open but not
		// on screen (ADR-0019 item 2).
		return done(Outcome{Skipped: "online"})
	}
	ok, err := s.wanted(ctx, q, n, now)
	if err != nil {
		return s.failed(ctx, q, j, err)
	}
	if !ok {
		return done(Outcome{Skipped: "muted"})
	}
	tokens, err := q.ListUserPushTokens(ctx, store.ListUserPushTokensParams{UserID: j.UserID, N: MaxTokensPerUser})
	if err != nil {
		return s.failed(ctx, q, j, fmt.Errorf("push token'ları: %w", err))
	}
	only := map[pgtype.UUID]bool{}
	for _, sid := range j.SessionIds {
		only[sid] = true
	}
	base := content(n)
	var o Outcome
	var again []pgtype.UUID
	var wait time.Duration
	for _, t := range tokens {
		if len(only) > 0 && !only[t.SessionID] {
			continue
		}
		m := base
		m.Token, m.TokenType, m.Platform = t.Token, t.TokenType, t.Platform
		o.target(t)
		sctx, cancel := context.WithTimeout(ctx, sendTimeout)
		err := s.cfg.Sender.Send(sctx, m)
		cancel()
		if err == nil {
			o.Sent++
			continue
		}
		if ctx.Err() != nil {
			return o, ctx.Err()
		}
		se := classified(err)
		o.Errors = append(o.Errors, TokenError{
			Platform: t.Platform, TokenType: t.TokenType, Kind: se.Kind.String(),
			Status: se.Status, Code: se.Code, Field: se.Field,
		})
		switch se.Kind {
		case InvalidToken:
			if _, err := q.DeleteInvalidPushToken(ctx, store.DeleteInvalidPushTokenParams{SessionID: t.SessionID, Token: t.Token}); err != nil {
				return o, fmt.Errorf("geçersiz push token'ı: %w", err)
			}
			o.Removed++
		case Rejected:
			o.Failed++
		default:
			o.Failed++
			again = append(again, t.SessionID)
			wait = max(wait, se.RetryAfter)
		}
	}
	if len(tokens) == 0 {
		o.Skipped = "no_token"
	}
	if len(again) > 0 && int(j.Attempts) < MaxAttempts {
		o.Retry = true
		return o, s.retry(ctx, q, j, again, wait)
	}
	return done(o)
}

// classified returns err as a *SendError; any other error is transient.
func classified(err error) *SendError {
	var se *SendError
	if !errors.As(err, &se) {
		return &SendError{Kind: Transient, Code: "error"}
	}
	return se
}

// failed retries a job that failed before sending (a database error).
func (s *Service) failed(ctx context.Context, q *store.Queries, j store.ClaimPushJobsRow, cause error) (Outcome, error) {
	if err := s.retry(ctx, q, j, nil, 0); err != nil {
		return Outcome{}, errors.Join(cause, err)
	}
	return Outcome{Retry: true}, cause
}

// wanted reads the recipient's preference for n. A now_started notice
// must pass the tayfa's preference and then its own "Şimdi bildirimleri"
// (issue #265; ADR-0038 §4).
func (s *Service) wanted(ctx context.Context, q *store.Queries, n note, now time.Time) (bool, error) {
	typ, scopeID, ok := scope(n)
	if !ok {
		return allowed(n.Type, "", time.Time{}, now), nil
	}
	yes, err := s.preferred(ctx, q, n, typ, scopeID, now)
	if err != nil || !yes || n.Type != notification.TypeNowStarted {
		return yes, err
	}
	return s.preferred(ctx, q, n, notification.ScopeTayfaNow, n.Tayfa, now)
}

// preferred reads the recipient's preference of one scope for n; none
// means level all.
func (s *Service) preferred(ctx context.Context, q *store.Queries, n note, typ string, scopeID id.ID, now time.Time) (bool, error) {
	p, err := q.GetNotificationPreference(ctx, store.GetNotificationPreferenceParams{
		UserID: n.User.PG(), ScopeType: typ, ScopeID: scopeID.PG(),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("tercih: %w", err)
	}
	until := time.Time{}
	if p.MutedUntil.Valid {
		until = p.MutedUntil.Time
	}
	return allowed(n.Type, p.Level, until, now), nil
}

// retry schedules the job again with exponential backoff (never sooner than
// FCM's Retry-After), for the given sessions only (nil: all).
func (s *Service) retry(ctx context.Context, q *store.Queries, j store.ClaimPushJobsRow, sessions []pgtype.UUID, after time.Duration) error {
	if int(j.Attempts) >= MaxAttempts {
		if err := q.DeletePushJob(ctx, j.NotificationID); err != nil {
			return fmt.Errorf("push işi: %w", err)
		}
		return nil
	}
	if err := q.RetryPushJob(ctx, store.RetryPushJobParams{
		NotificationID: j.NotificationID, NextAttemptAt: ts(s.now().Add(Backoff(int(j.Attempts), after))), SessionIds: sessions,
	}); err != nil {
		return fmt.Errorf("push yeniden deneme: %w", err)
	}
	return nil
}

// Backoff is the wait after the attempt-th failed attempt (1-based): 30 s,
// 1, 2, 4 minutes…, at most 30 minutes, and never less than retryAfter
// (itself capped at an hour).
func Backoff(attempt int, retryAfter time.Duration) time.Duration {
	d := backoffBase
	for i := 1; i < attempt && d < backoffMax; i++ {
		d *= 2
	}
	d = min(d, backoffMax)
	return max(d, min(retryAfter, time.Hour))
}

func uuidOf(u pgtype.UUID) id.ID { return id.ID(u.Bytes) }
