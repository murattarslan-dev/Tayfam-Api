package tek

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// serviceSpec describes one service. Only the variables named here reach
// the process: a compromised gateway never sees a key or a password.
type serviceSpec struct {
	name string
	uid  int
	ops  string // probe address
	db   bool   // has its own database, migrated before start
	// config and secrets are passed through under their own names.
	config, secrets []string
	// fixed are the in-container addresses.
	fixed map[string]string
	// calls are the services this one calls with a service token.
	calls []string
}

const (
	gatewayAddr      = "127.0.0.1:8080"
	identityGRPCAddr = "127.0.0.1:9091"
	coreGRPCAddr     = "127.0.0.1:9092"
	chatGRPCAddr     = "127.0.0.1:9093"
	chatHTTPAddr     = "127.0.0.1:8083"

	tunnelUID = 10005
)

// commonConfig is not secret and goes to every service.
var commonConfig = []string{"TAYFAM_ENV", "LOG_LEVEL", "SHUTDOWN_DRAIN_DELAY", "AUTH_ISSUER", "AUTH_AUDIENCE"}

var services = []serviceSpec{
	{
		name: "identity", uid: 10001, ops: "127.0.0.1:8181", db: true,
		config: []string{
			"GOOGLE_CLIENT_IDS", "CONSENT_PRIVACY_NOTICE_VERSION", "CONSENT_TERMS_VERSION",
			"INTEGRITY_MODE", "INTEGRITY_ANDROID_PACKAGE", "INTEGRITY_ANDROID_CERT_SHA256",
			"ADMIN_GOOGLE_CLIENT_ID",
		},
		secrets: []string{
			"AUTH_SIGNING_KEY", "IDENTITY_BIRTHDATE_KEYS", "IDENTITY_DATA_EXPORT_KEYS",
			"INTEGRITY_SERVICE_ACCOUNT",
			"APPLE_CLIENT_IDS", "APPLE_TEAM_ID", "APPLE_KEY_ID", "APPLE_PRIVATE_KEY",
		},
		fixed: map[string]string{"GRPC_ADDR": identityGRPCAddr, "CORE_GRPC_ADDR": coreGRPCAddr, "CHAT_GRPC_ADDR": chatGRPCAddr},
		calls: []string{"core", "chat"},
	},
	{
		name: "core", uid: 10002, ops: "127.0.0.1:8182", db: true,
		config:  []string{"DISCOVER_ENABLED"},
		secrets: []string{"MEDIA_R2_ACCOUNT_ID", "MEDIA_R2_BUCKET", "MEDIA_R2_ACCESS_KEY_ID", "MEDIA_R2_SECRET_ACCESS_KEY"},
		fixed:   map[string]string{"GRPC_ADDR": coreGRPCAddr, "IDENTITY_GRPC_ADDR": identityGRPCAddr, "CHAT_GRPC_ADDR": chatGRPCAddr},
		calls:   []string{"identity", "chat"},
	},
	{
		name: "chat", uid: 10003, ops: "127.0.0.1:8183", db: true,
		config:  []string{"CHAT_FCM_REQUIRED"},
		secrets: []string{"CHAT_MESSAGE_KEYS", "CHAT_FCM_SERVICE_ACCOUNT"},
		fixed:   map[string]string{"GRPC_ADDR": chatGRPCAddr, "HTTP_ADDR": chatHTTPAddr, "IDENTITY_GRPC_ADDR": identityGRPCAddr, "CORE_GRPC_ADDR": coreGRPCAddr},
		calls:   []string{"core"},
	},
	{
		name: "gateway", uid: 10004, ops: "127.0.0.1:8184",
		config: []string{
			"TRUST_CF_CONNECTING_IP", "ADMIN_HOST", "CF_ACCESS_TEAM_DOMAIN", "CF_ACCESS_AUD", "ADMIN_GOOGLE_CLIENT_ID",
			"CLIENT_MIN_VERSION_ANDROID", "CLIENT_LATEST_VERSION_ANDROID", "CLIENT_MIN_VERSION_IOS", "CLIENT_LATEST_VERSION_IOS",
		},
		fixed: map[string]string{
			"HTTP_ADDR": gatewayAddr, "IDENTITY_GRPC_ADDR": identityGRPCAddr, "CORE_GRPC_ADDR": coreGRPCAddr,
			"CHAT_GRPC_ADDR": chatGRPCAddr, "CHAT_REALTIME_URL": "http://" + chatHTTPAddr,
		},
	},
}

type lookup func(string) (string, bool)

// ParseEnvFile reads NAME=value lines; blank lines and # comments, also
// after a value, are skipped. It holds the settings that are not secret (deploy/railway/prod.env).
func ParseEnvFile(b []byte) (map[string]string, error) {
	out := map[string]string{}
	for n, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("ayar dosyası satır %d: AD=değer olmalı", n+1)
		}
		v, _, _ = strings.Cut(v, " #")
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

func (s serviceSpec) prefix() string { return strings.ToUpper(s.name) + "_DB_" }

// dbEnv returns the connection settings of the service's own database.
// owner selects the migration user (ADR-0015).
func (s serviceSpec) dbEnv(get lookup, owner bool) ([]string, error) {
	user, key := s.name+"_app", s.prefix()+"APP_PASSWORD"
	if owner {
		user, key = s.name, s.prefix()+"OWNER_PASSWORD"
	}
	host, _ := get("DB_HOST")
	pass, _ := get(key)
	if host == "" || pass == "" {
		return nil, fmt.Errorf("DB_HOST ve %s zorunlu", key)
	}
	env := []string{"DB_HOST=" + host, "DB_NAME=" + s.name, "DB_USER=" + user, "DB_PASSWORD=" + pass}
	for _, k := range []string{"DB_PORT", "DB_SSLMODE"} {
		if v, ok := get(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env, nil
}

// environ builds the complete environment of the service. dir holds its
// token files.
func (s serviceSpec) environ(get lookup, dir, jwksURL string) ([]string, error) {
	var env []string
	for _, k := range slices.Concat(commonConfig, s.config, s.secrets) {
		if v, ok := get(k); ok && v != "" {
			env = append(env, k+"="+v)
		}
	}
	for k, v := range s.fixed {
		env = append(env, k+"="+v)
	}
	env = append(env, "OPS_ADDR="+s.ops)
	if s.db {
		db, err := s.dbEnv(get, false)
		if err != nil {
			return nil, err
		}
		env = append(env, db...)
		env = append(env,
			"SERVICE_TOKEN_ISSUER="+Issuer, "SERVICE_NAMESPACE="+Namespace, "SERVICE_TOKEN_JWKS_URL="+jwksURL,
			"SERVICE_TOKEN_CA_FILE="+dir+"/ca.crt", "SERVICE_TOKEN_API_TOKEN_FILE="+dir+"/kube-api")
		for _, t := range s.calls {
			env = append(env, "SERVICE_TOKEN_FILE_"+strings.ToUpper(t)+"="+dir+"/"+t)
		}
	}
	slices.Sort(env)
	return env, nil
}

// checkUnknown rejects settings no service receives, so a typo or a setting
// added only for Kubernetes is noticed at start.
func checkUnknown(file map[string]string) error {
	known := slices.Clone(commonConfig)
	for _, s := range services {
		known = append(known, s.config...)
	}
	var errs []error
	for k := range file {
		if !slices.Contains(known, k) {
			errs = append(errs, fmt.Errorf("%s hiçbir servise verilmiyor (internal/tek/services.go)", k))
		}
	}
	return errors.Join(errs...)
}
