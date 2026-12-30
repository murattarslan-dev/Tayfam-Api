// Command tek runs the whole backend in one container (ADR-0054): the four
// services, their migrations and the Cloudflare tunnel.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/config"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/logx"
	"github.com/murattarslan-dev/tayfam-api/internal/tek"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "tek: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := config.New(os.LookupEnv)
	cfg := tek.Config{
		BinDir:     c.String("TEK_BIN_DIR", "/app"),
		EnvFile:    c.String("TEK_ENV_FILE", "/app/prod.env"),
		HealthAddr: ":" + c.String("PORT", "8000"),
		Lookup:     os.LookupEnv,
		Out:        os.Stdout,
		Log:        logx.New(os.Stdout, "tek", "prod", logx.ParseLevel("info")),
	}
	if err := c.Err(); err != nil {
		return fmt.Errorf("yapılandırma hatalı:\n%w", err)
	}
	return tek.Run(ctx, cfg)
}
