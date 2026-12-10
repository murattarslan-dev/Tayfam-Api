package push_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/apperr"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/push"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/push/fcm/fcmtest"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// jobLine is one "push işi" log line.
type jobLine struct {
	Level      string         `json:"level"`
	Msg        string         `json:"msg"`
	Bildirim   string         `json:"bildirim"`
	Tur        string         `json:"tur"`
	Sonuc      string         `json:"sonuc"`
	Gonderilen int            `json:"gonderilen"`
	Silinen    int            `json:"silinen"`
	Basarisiz  int            `json:"basarisiz"`
	Hedefler   map[string]int `json:"hedefler"`
	Hatalar    []struct {
		Platform  string `json:"platform"`
		TokenType string `json:"token_type"`
		Sonuc     string `json:"sonuc"`
		HTTP      int    `json:"http"`
		Kod       string `json:"kod"`
		Alan      string `json:"alan"`
	} `json:"hatalar"`
}

// jobLines returns the "push işi" lines logged so far.
func (e *env) jobLines(t *testing.T) []jobLine {
	t.Helper()
	var out []jobLine
	for l := range strings.Lines(e.log.String()) {
		var j jobLine
		if err := json.Unmarshal([]byte(l), &j); err != nil {
			t.Fatalf("log satırı JSON değil: %q", l)
		}
		if j.Msg == "push işi" {
			out = append(out, j)
		}
	}
	return out
}

// Every job writes exactly one line: type, result, counts, the platform
// and token type mix, and for each failure FCM's status, code and field.
// No token and no user ID reaches it (T-75).
func TestOutcomeIsLogged(t *testing.T) {
	e := setup(t, true)
	u := id.New()
	toks := map[string]struct{ platform, typ string }{
		"fidSECRETgone":   {push.PlatformAndroid, push.TokenTypeFID},
		"tok:SECRETok":    {push.PlatformIOS, push.TokenTypeRegistration},
		"tok:SECRETflaky": {push.PlatformAndroid, push.TokenTypeRegistration},
		"tok:SECRETpay":   {push.PlatformAndroid, push.TokenTypeRegistration},
	}
	for tok, v := range toks {
		must(t, e.svc.Register(ctx, caller(u), v.platform, tok, v.typ))
	}
	e.fcm.Answer("fidSECRETgone", fcmtest.BadFID)
	e.fcm.Answer("tok:SECRETflaky", fcmtest.Unavailable)
	e.fcm.Answer("tok:SECRETpay", fcmtest.BadPayload)
	e.announce(t, u)
	e.drain(t)

	lines := e.jobLines(t)
	if len(lines) != 1 {
		t.Fatalf("iş başına bir satır olmalı: %+v", lines)
	}
	l := lines[0]
	if l.Level != "WARN" || l.Tur != "announcement" || l.Sonuc != "retry" || l.Bildirim == "" ||
		l.Gonderilen != 1 || l.Silinen != 1 || l.Basarisiz != 2 {
		t.Fatalf("satır = %+v", l)
	}
	if l.Hedefler["android/fid"] != 1 || l.Hedefler["ios/registration_token"] != 1 || l.Hedefler["android/registration_token"] != 2 {
		t.Fatalf("hedefler = %v", l.Hedefler)
	}
	got := map[string]string{}
	for _, h := range l.Hatalar {
		got[h.Platform+"/"+h.TokenType+"/"+h.Sonuc] = strings.Join([]string{itoa(h.HTTP), h.Kod, h.Alan}, " ")
	}
	want := map[string]string{
		"android/fid/invalid_token":            "400 INVALID_ARGUMENT message.fid",
		"android/registration_token/transient": "503 UNAVAILABLE ",
		"android/registration_token/rejected":  "400 INVALID_ARGUMENT message.android.ttl",
	}
	if len(got) != len(want) {
		t.Fatalf("hatalar = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("hata %s = %q, beklenen %q (hepsi %v)", k, got[k], v, got)
		}
	}

	// The retry succeeds: INFO, sent.
	e.now = e.now.Add(time.Hour)
	e.drain(t)
	lines = e.jobLines(t)
	if len(lines) != 2 || lines[1].Level != "INFO" || lines[1].Sonuc != "sent" || lines[1].Gonderilen != 1 ||
		lines[1].Hedefler["android/registration_token"] != 1 || len(lines[1].Hatalar) != 0 {
		t.Fatalf("yeniden deneme satırı = %+v", lines[len(lines)-1])
	}

	// Skips are logged at INFO with their reason.
	e.pres.online[u] = true
	e.announce(t, u)
	e.drain(t)
	other := id.New()
	e.announce(t, other)
	e.drain(t)
	lines = e.jobLines(t)
	if len(lines) != 4 || lines[2].Sonuc != "skipped:online" || lines[2].Level != "INFO" ||
		lines[3].Sonuc != "skipped:no_token" || lines[3].Level != "INFO" {
		t.Fatalf("atlama satırları = %+v", lines[2:])
	}

	logs := e.log.String()
	for _, bad := range []string{"SECRET", u.String(), other.String(), "fake-access", "Invalid FID", "Invalid value", "description"} {
		if strings.Contains(logs, bad) {
			t.Fatalf("log %q içeriyor:\n%s", bad, logs)
		}
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// The panel's test push (T-75) goes to every token of the user, even while
// online, reports FCM's answer per token with a six-character prefix,
// deletes nothing, queues nothing and logs no token or user.
func TestSendTest(t *testing.T) {
	e := setup(t, true)
	u := id.New()
	must(t, e.svc.Register(ctx, caller(u), push.PlatformAndroid, "fidSECRETgone", push.TokenTypeFID))
	must(t, e.svc.Register(ctx, caller(u), push.PlatformIOS, "tok:SECRETok", push.TokenTypeRegistration))
	e.fcm.Answer("fidSECRETgone", fcmtest.Unregistered)
	e.pres.online[u] = true
	rs, err := e.svc.SendTest(ctx, u)
	must(t, err)
	if len(rs) != 2 {
		t.Fatalf("sonuçlar = %+v", rs)
	}
	got := map[string]push.TestResult{}
	for _, r := range rs {
		got[r.Platform] = r
	}
	a, i := got[push.PlatformAndroid], got[push.PlatformIOS]
	if a.TokenPrefix != "fidSEC" || a.TokenType != push.TokenTypeFID || a.Outcome != "invalid_token" || a.Status != 404 || a.Code != "UNREGISTERED" {
		t.Fatalf("android = %+v", a)
	}
	if i.TokenPrefix != "tok:SE" || i.Outcome != push.TestSent || i.Status != 200 || i.Code != "" {
		t.Fatalf("ios = %+v", i)
	}
	if len(e.tokens(t, u)) != 2 || e.queued(t) != 0 {
		t.Fatal("test push token sildi ya da iş bıraktı")
	}
	sent := e.fcm.Sent()
	if len(sent) != 2 {
		t.Fatalf("gönderilen = %v", sent)
	}
	for _, m := range sent {
		d := m["data"].(map[string]any)
		if d["type"] != push.TypeTest || d["notification_id"] == "" || len(d) != 4 {
			t.Fatalf("veri = %v", d)
		}
	}
	logs := e.log.String()
	if !strings.Contains(logs, `"msg":"test push"`) {
		t.Fatalf("log yok: %s", logs)
	}
	for _, bad := range []string{"SECRET", u.String()} {
		if strings.Contains(logs, bad) {
			t.Fatalf("log %q içeriyor:\n%s", bad, logs)
		}
	}
	// A user without tokens: no results, no error.
	if rs, err := e.svc.SendTest(ctx, id.New()); err != nil || len(rs) != 0 {
		t.Fatalf("token'sız: %v %v", rs, err)
	}
	// Push not configured.
	off := setup(t, false)
	if _, err := off.svc.SendTest(ctx, u); !errors.Is(err, apperr.ErrPushDisabled) {
		t.Fatalf("kapalı: %v", err)
	}
}
