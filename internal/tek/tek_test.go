package tek

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
)

func verifier(t *testing.T, iss *issuer, service, bearer string) *auth.ServiceVerifier {
	t.Helper()
	url, ca, stop, err := iss.serve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("CA okunamadı")
	}
	v, err := auth.NewServiceVerifier(auth.ServiceVerifierConfig{
		Issuer: Issuer, Audience: auth.ServiceAudience(service), JWKSURL: url,
		Client:      &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
		BearerToken: func() (string, error) { return bearer, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The services' own verifier accepts the tokens, for one target only.
func TestServiceTokens(t *testing.T) {
	iss, err := newIssuer(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := iss.token("identity", "core")
	if err != nil {
		t.Fatal(err)
	}
	c, err := verifier(t, iss, "core", iss.bearer).Verify(t.Context(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if c.Account != (auth.ServiceAccount{Namespace: Namespace, Name: "tayfam-identity"}) {
		t.Errorf("hesap: %+v", c.Account)
	}
	if _, err := verifier(t, iss, "chat", iss.bearer).Verify(t.Context(), tok); err == nil {
		t.Error("core için verilen token chat'te geçti")
	}
	if _, err := verifier(t, iss, "core", "yanlış").Verify(t.Context(), tok); err == nil {
		t.Error("anahtar ucu parolasız okundu")
	}
	other, err := newIssuer(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier(t, other, "core", other.bearer).Verify(t.Context(), tok); err == nil {
		t.Error("başka anahtarla imzalanan token geçti")
	}
	old, err := newIssuer(func() time.Time { return time.Now().Add(-time.Hour) })
	if err != nil {
		t.Fatal(err)
	}
	stale, err := old.token("identity", "core")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier(t, old, "core", old.bearer).Verify(t.Context(), stale); err == nil {
		t.Error("süresi dolmuş token geçti")
	}
}

// Every service gets its own secrets and nobody else's.
func TestEnvironmentsAreSeparate(t *testing.T) {
	owner := map[string]string{}
	all := map[string]string{"DB_HOST": "pg", "TUNNEL_TOKEN": "tünel-değeri", "RAILWAY_TOKEN": "yabancı-değer"}
	for _, s := range services {
		for _, k := range s.secrets {
			all[k] = "gizli-" + k
			owner["gizli-"+k] = s.name
		}
		if s.db {
			all[s.prefix()+"APP_PASSWORD"] = "app-" + s.name
			owner["app-"+s.name] = s.name
			all[s.prefix()+"OWNER_PASSWORD"] = "sahip-" + s.name
		}
	}
	get := func(k string) (string, bool) { v, ok := all[k]; return v, ok }
	for _, s := range services {
		env, err := s.environ(get, "/d", "https://127.0.0.1/k")
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(env, "\n")
		for v, o := range owner {
			if got := strings.Contains(joined, "="+v); got != (o == s.name) {
				t.Errorf("%s: %q görünüyor=%v, sahibi %s", s.name, v, got, o)
			}
		}
		for _, v := range []string{"sahip-", "tünel-", "yabancı-"} {
			if strings.Contains(joined, v) {
				t.Errorf("%s: %s görünüyor", s.name, v)
			}
		}
	}
}

func TestUsersAndAddressesAreUnique(t *testing.T) {
	seen := map[any]bool{tunnelUID: true}
	for _, s := range services {
		for _, v := range []any{s.uid, s.ops, s.fixed["GRPC_ADDR"], s.fixed["HTTP_ADDR"]} {
			if v == "" {
				continue
			}
			if seen[v] {
				t.Errorf("%s: %v iki kez", s.name, v)
			}
			seen[v] = true
			if a, ok := v.(string); ok && !strings.HasPrefix(a, "127.0.0.1:") {
				t.Errorf("%s dışarıya açık: %s", s.name, a)
			}
		}
	}
}

// Every secret and database variable of the Kubernetes manifests has a
// place here, so nothing is lost in the move.
func TestCoversKubernetesManifests(t *testing.T) {
	name := regexp.MustCompile(`name: ([A-Z][A-Z0-9_]+)\b`)
	for _, s := range services {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "base", s.name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		_, main, _ := strings.Cut(string(b), "\n      containers:")
		get := func(k string) (string, bool) { return "x", true }
		env, err := s.environ(get, "/d", "u")
		if err != nil {
			t.Fatal(err)
		}
		var have []string
		for _, e := range env {
			k, _, _ := strings.Cut(e, "=")
			have = append(have, k)
		}
		for _, m := range name.FindAllStringSubmatch(main, -1) {
			if !slices.Contains(have, m[1]) {
				t.Errorf("%s: %s eksik", s.name, m[1])
			}
		}
	}
}

func TestProdEnvMatchesOverlay(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "railway", "prod.env"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseEnvFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkUnknown(got); err != nil {
		t.Error(err)
	}
	k, err := os.ReadFile(filepath.Join("..", "..", "deploy", "apps", "prod", "kustomization.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`(?m)^      - ([A-Z][A-Z0-9_]+)=(\S*)`).FindAllStringSubmatch(string(k), -1) {
		if m[1] == "SERVICE_TOKEN_ISSUER" {
			continue
		}
		if got[m[1]] != m[2] {
			t.Errorf("%s: prod.env %q, overlay %q", m[1], got[m[1]], m[2])
		}
	}
	if err := checkUnknown(map[string]string{"YAZIM_HATASI": "1"}); err == nil {
		t.Error("bilinmeyen ayar kabul edildi")
	}
}

func TestMapTunnelHost(t *testing.T) {
	f := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(f, []byte("127.0.0.1 localhost"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mapTunnelHost(f); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "127.0.0.1 localhost\n127.0.0.1 "+tunnelHost+"\n" {
		t.Errorf("%q", b)
	}
}
