package tek

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const (
	stopTimeout  = 25 * time.Second
	startTimeout = 90 * time.Second
	dbTimeout    = 60 * time.Second
)

// Config configures Run.
type Config struct {
	// BinDir holds gateway, identity, core, chat and cloudflared.
	BinDir string
	// EnvFile holds the settings that are not secret.
	EnvFile string
	// HealthAddr serves the platform's health check: 200 once every service
	// is ready.
	HealthAddr string
	Lookup     func(string) (string, bool)
	Out        io.Writer
	Log        *slog.Logger
}

type child struct {
	name string
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

// Run migrates the databases, starts the services and then the tunnel. It
// returns when ctx is done or when any process exits: the platform restarts
// the container as a whole.
func Run(ctx context.Context, c Config) (err error) {
	b, err := os.ReadFile(c.EnvFile)
	if err != nil {
		return fmt.Errorf("ayar dosyası: %w", err)
	}
	file, err := ParseEnvFile(b)
	if err != nil {
		return err
	}
	if err := checkUnknown(file); err != nil {
		return err
	}
	get := func(k string) (string, bool) {
		if v, ok := c.Lookup(k); ok {
			return v, true
		}
		v, ok := file[k]
		return v, ok
	}
	// Separate users keep one service from reading another's environment and
	// token files. Only root can start them; prod refuses to run without.
	isolate := os.Geteuid() == 0
	if env, _ := get("TAYFAM_ENV"); !isolate && env != "local" {
		return errors.New("container root ile başlamalı: servisler ayrı kullanıcılara ayrılır")
	}

	iss, err := newIssuer(time.Now)
	if err != nil {
		return err
	}
	jwksURL, ca, stopKeys, err := iss.serve(ctx)
	if err != nil {
		return err
	}
	defer stopKeys()
	root, err := os.MkdirTemp("", "tek-")
	if err != nil {
		return fmt.Errorf("token dizini: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()
	if err := os.Chmod(root, 0o711); err != nil { // #nosec G302 -- traversal only; each directory below is private
		return fmt.Errorf("token dizini: %w", err)
	}

	r := &runner{c: c, isolate: isolate, exited: make(chan *child, len(services)+1)}
	for _, s := range services {
		if s.db {
			if err := r.prepare(filepath.Join(root, s.name), s, iss, ca); err != nil {
				return err
			}
			if err := r.migrate(ctx, s, get); err != nil {
				return err
			}
		}
	}

	defer func() { r.stop() }()
	for _, s := range services {
		env, err := s.environ(get, filepath.Join(root, s.name), jwksURL)
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		if err := r.start(s.name, s.uid, env); err != nil {
			return err
		}
	}
	health := &http.Server{Addr: c.HealthAddr, Handler: http.HandlerFunc(healthHandler), ReadHeaderTimeout: 5 * time.Second}
	healthErr := make(chan error, 1)
	go func() { healthErr <- health.ListenAndServe() }()
	defer func() { _ = health.Close() }()

	refresh := time.NewTicker(tokenRefresh)
	defer refresh.Stop()
	ready := time.NewTicker(500 * time.Millisecond)
	defer ready.Stop()
	deadline := time.After(startTimeout)
	for {
		select {
		case <-ctx.Done():
			c.Log.Info("kapanış sinyali alındı")
			return nil
		case ch := <-r.exited:
			return fmt.Errorf("%s durdu: %w", ch.name, ch.err)
		case err := <-healthErr:
			return fmt.Errorf("sağlık ucu: %w", err)
		case <-refresh.C:
			for _, s := range services {
				if err := r.tokens(filepath.Join(root, s.name), s, iss); err != nil {
					return err
				}
			}
		case <-deadline:
			return errors.New("servisler zamanında hazır olmadı")
		case <-ready.C:
			if !allReady(ctx) {
				continue
			}
			ready.Stop()
			deadline = nil
			if err := r.startTunnel(get); err != nil {
				return err
			}
			c.Log.Info("servisler hazır")
		}
	}
}

type runner struct {
	c        Config
	isolate  bool
	children []*child
	exited   chan *child
}

func (r *runner) uid(u int) int {
	if r.isolate {
		return u
	}
	return 0
}

// prepare creates the service's private directory with everything it needs
// to verify and present service tokens.
func (r *runner) prepare(dir string, s serviceSpec, iss *issuer, ca []byte) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("%s token dizini: %w", s.name, err)
	}
	if u := r.uid(s.uid); u != 0 {
		if err := os.Chown(dir, u, u); err != nil {
			return fmt.Errorf("%s token dizini: %w", s.name, err)
		}
	}
	for name, b := range map[string][]byte{"ca.crt": ca, "kube-api": []byte(iss.bearer)} {
		if err := writeSecret(dir, name, r.uid(s.uid), b); err != nil {
			return err
		}
	}
	return r.tokens(dir, s, iss)
}

func (r *runner) tokens(dir string, s serviceSpec, iss *issuer) error {
	for _, to := range s.calls {
		tok, err := iss.token(s.name, to)
		if err != nil {
			return err
		}
		if err := writeSecret(dir, to, r.uid(s.uid), []byte(tok)); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) command(ctx context.Context, bin string, uid int, env []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, filepath.Join(r.c.BinDir, bin), args...) // #nosec G204 -- fixed names from services.go
	cmd.Env = env
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = r.c.Out, r.c.Out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if u := r.uid(uid); u != 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(u), Gid: uint32(u), Groups: []uint32{}} // #nosec G115 -- small constants
	}
	return cmd
}

// migrate applies the service's migrations as the database owner. The
// database may still be starting, so it retries for a minute.
func (r *runner) migrate(ctx context.Context, s serviceSpec, get lookup) error {
	env, err := s.dbEnv(get, true)
	if err != nil {
		return err
	}
	for _, k := range commonConfig {
		if v, ok := get(k); ok {
			env = append(env, k+"="+v)
		}
	}
	end := time.Now().Add(dbTimeout)
	for {
		err := r.command(ctx, s.name, s.uid, env, "migrate").Run()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || time.Now().After(end) {
			return fmt.Errorf("%s migration: %w", s.name, err)
		}
		time.Sleep(3 * time.Second)
	}
}

func (r *runner) start(name string, uid int, env []string, args ...string) error {
	// Not tied to a context: stop() ends children in order.
	cmd := r.command(context.Background(), name, uid, env, args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s başlatılamadı: %w", name, err)
	}
	ch := &child{name: name, cmd: cmd, done: make(chan struct{})}
	r.children = append(r.children, ch)
	go func() {
		ch.err = cmd.Wait()
		if ch.err == nil {
			ch.err = errors.New("beklenmedik çıkış")
		}
		close(ch.done)
		r.exited <- ch
	}()
	return nil
}

// tunnelHost is the address the tunnel's routes point to since the
// Kubernetes days. Mapping it to this container keeps the Cloudflare
// settings valid for both, so moving back needs no panel change.
const tunnelHost = "gateway.tayfam-prod.svc.cluster.local"

func mapTunnelHost(path string) (err error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0) // #nosec G304 -- /etc/hosts
	if err != nil {
		return fmt.Errorf("hosts: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := io.WriteString(f, "\n127.0.0.1 "+tunnelHost+"\n"); err != nil {
		return fmt.Errorf("hosts: %w", err)
	}
	return nil
}

// startTunnel starts cloudflared, the only way in. Without a token (a trial
// before the switch) the services run but nothing reaches them.
func (r *runner) startTunnel(get lookup) error {
	token, _ := get("TUNNEL_TOKEN")
	if token == "" {
		r.c.Log.Warn("TUNNEL_TOKEN yok; tünel kapalı")
		return nil
	}
	if r.isolate {
		if err := mapTunnelHost("/etc/hosts"); err != nil {
			return err
		}
	}
	return r.start("cloudflared", tunnelUID, []string{"TUNNEL_TOKEN=" + token, "HOME=/tmp"},
		"tunnel", "--no-autoupdate", "--protocol", "http2", "--metrics", "127.0.0.1:2000", "run")
}

// stop ends the tunnel first, then the services, newest first, and kills
// what has not exited in time.
func (r *runner) stop() {
	timeout := time.After(stopTimeout)
	for i := len(r.children) - 1; i >= 0; i-- {
		_ = r.children[i].cmd.Process.Signal(syscall.SIGTERM)
	}
	for _, ch := range r.children {
		select {
		case <-ch.done:
		case <-timeout:
			for _, c := range r.children {
				_ = c.cmd.Process.Kill()
			}
			return
		}
	}
}

func allReady(ctx context.Context) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	for _, s := range services {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.ops+"/readyz", http.NoBody)
		if err != nil {
			return false
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false
		}
	}
	return true
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	if !allReady(r.Context()) {
		http.Error(w, "hazır değil", http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, "ok\n")
}
