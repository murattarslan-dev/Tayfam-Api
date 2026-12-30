// Package tek runs the four services, their migrations and cloudflared in
// one container (ADR-0054). It takes the place of what Kubernetes provided:
// process supervision and short-lived service identities (ADR-0013).
package tek

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/auth"
)

const (
	// Issuer is the service token issuer inside the container.
	Issuer = "https://tek.tayfam.internal"
	// Namespace is the namespace part of every service account.
	Namespace = "tayfam-prod"

	tokenTTL     = 10 * time.Minute
	tokenRefresh = 4 * time.Minute
	jwksPath     = "/openid/v1/jwks"
)

var b64 = base64.RawURLEncoding

// issuer signs service tokens with a key that lives only in this process:
// it is created at start, never written and dies with the container.
// Services verify the tokens exactly as they verify Kubernetes' tokens.
type issuer struct {
	key    *ecdsa.PrivateKey
	kid    string
	point  []byte // uncompressed public key: 4 || X || Y
	bearer string
	now    func() time.Time
}

func newIssuer(now func() time.Time) (*issuer, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("servis anahtarı: %w", err)
	}
	point, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("servis açık anahtarı: %w", err)
	}
	sum := sha256.Sum256(point)
	return &issuer{key: key, kid: b64.EncodeToString(sum[:]), point: point, bearer: rand.Text(), now: now}, nil
}

// token returns a token that identifies service from to service to only.
func (i *issuer) token(from, to string) (string, error) {
	now := i.now()
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": i.kid, "typ": "JWT"})
	if err != nil {
		return "", fmt.Errorf("token başlığı: %w", err)
	}
	payload, err := json.Marshal(map[string]any{
		"iss": Issuer,
		"aud": []string{auth.ServiceAudience(to)},
		"sub": auth.ServiceAccount{Namespace: Namespace, Name: "tayfam-" + from}.Subject(),
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(tokenTTL).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("token içeriği: %w", err)
	}
	signed := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, i.key, digest[:])
	if err != nil {
		return "", fmt.Errorf("token imzası: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signed + "." + b64.EncodeToString(sig), nil
}

// ServeHTTP answers the key endpoint, as the API server does.
func (i *issuer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	want := "Bearer " + i.bearer
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet || r.URL.Path != jwksPath {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/jwk-set+json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": i.kid,
		"x": b64.EncodeToString(i.point[1:33]), "y": b64.EncodeToString(i.point[33:]),
	}}})
}

// serve starts the key endpoint on a loopback port with a certificate made
// for this run and returns its URL and the certificate to trust.
func (i *issuer) serve(ctx context.Context) (url string, caPEM []byte, stop func(), err error) {
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "tek"},
		NotBefore:    i.now().Add(-time.Hour),
		NotAfter:     i.now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		IsCA:         true, BasicConstraintsValid: true,
	}, &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "tek"}}, &i.key.PublicKey, i.key)
	if err != nil {
		return "", nil, nil, fmt.Errorf("yerel sertifika: %w", err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, nil, fmt.Errorf("anahtar ucu: %w", err)
	}
	srv := &http.Server{
		Handler: i, ReadHeaderTimeout: 5 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: i.key}},
		},
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return "https://" + ln.Addr().String() + jwksPath, ca, func() { _ = srv.Close() }, nil
}

// writeSecret replaces name in dir atomically; only uid may read it.
func writeSecret(dir, name string, uid int, b []byte) error {
	tmp := filepath.Join(dir, "."+name)
	if err := os.WriteFile(tmp, b, 0o400); err != nil {
		return fmt.Errorf("%s yazılamadı: %w", name, err)
	}
	var err error
	if uid != 0 {
		err = os.Chown(tmp, uid, uid)
	}
	if err = errors.Join(err, os.Rename(tmp, filepath.Join(dir, name))); err != nil {
		return errors.Join(fmt.Errorf("%s yerleştirilemedi: %w", name, err), os.Remove(tmp))
	}
	return nil
}
