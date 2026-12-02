package corerelay

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/outbox"
)

func TestRequest(t *testing.T) {
	up, msg := id.New(), id.New()
	payload, _ := json.Marshal(map[string]string{"upload_id": up.String(), "message_id": msg.String()})
	e := outbox.Event{ID: id.New(), Type: TypeMediaReleased, Payload: payload, OccurredAt: time.Now()}
	req, err := Request(e)
	if err != nil {
		t.Fatal(err)
	}
	r := req.GetMediaReleased()
	if req.GetEventId() != e.ID.String() || r.GetUploadId() != up.String() || r.GetMessageId() != msg.String() {
		t.Fatalf("istek = %v", req)
	}
	for name, ev := range map[string]outbox.Event{
		"başka tür":  {ID: id.New(), Type: "channel.message_created", Payload: payload},
		"bozuk yük":  {ID: id.New(), Type: TypeMediaReleased, Payload: []byte(`{"upload_id":"x","message_id":"y"}`)},
		"json değil": {ID: id.New(), Type: TypeMediaReleased, Payload: []byte(`[`)},
	} {
		if _, err := Request(ev); err == nil {
			t.Errorf("%s: hata bekleniyordu", name)
		}
	}
	if len(Types) != 2 || Types[0] != TypeMediaReleased || Types[1] != TypeRequestsCounted {
		t.Fatalf("core'a giden türler: %v", Types)
	}
}

// TestRequestsCountedRequest (T-15): the stored count becomes core's
// request; a malformed payload is refused.
func TestRequestsCountedRequest(t *testing.T) {
	u := id.New()
	start := time.Now().Add(-24 * time.Hour).UTC().Truncate(time.Second)
	payload, _ := json.Marshal(requestsPayload{UserID: u.String(), LimitDays: 3, WindowStart: start})
	req, err := Request(outbox.Event{ID: id.New(), Type: TypeRequestsCounted, Payload: payload, OccurredAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	r := req.GetRequestsCounted()
	if r.GetUserId() != u.String() || r.GetLimitDays() != 3 || !r.GetWindowStart().AsTime().Equal(start) {
		t.Fatalf("istek = %v", req)
	}
	for name, p := range map[string]string{
		"kişi":    `{"user_id":"x","limit_days":3,"window_start":"2026-12-01T00:00:00Z"}`,
		"sayı":    `{"user_id":"` + u.String() + `","limit_days":0,"window_start":"2026-12-01T00:00:00Z"}`,
		"pencere": `{"user_id":"` + u.String() + `","limit_days":3}`,
	} {
		if _, err := Request(outbox.Event{ID: id.New(), Type: TypeRequestsCounted, Payload: []byte(p)}); err == nil {
			t.Errorf("%s: hata bekleniyordu", name)
		}
	}
}
