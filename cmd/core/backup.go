package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/backup"
	"github.com/murattarslan-dev/tayfam-api/internal/core/app/media"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/config"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/logx"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/objstore"
)

const (
	backupCommand = "backup"
	backupTimeout = 40 * time.Minute
)

// runBackup is the last step of the nightly backup CronJob (ADR-0052). The
// dumps are already on the pod's volume; this process has no database
// credentials and only the public half of the age key.
func runBackup() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()

	c := config.New(os.LookupEnv)
	env := c.OneOf("TAYFAM_ENV", "local", "local", "dev", "prod")
	log := logx.New(os.Stdout, "core-backup", env, logx.ParseLevel(c.String("LOG_LEVEL", "info")))
	dir := c.Required("BACKUP_DIR")
	recipient := c.Required("BACKUP_AGE_RECIPIENT")
	r2, err := media.LoadR2(c, env)
	if err = errors.Join(c.Err(), err); err != nil {
		return fmt.Errorf("yapılandırma hatalı:\n%w", err)
	}
	if r2 == nil {
		return errors.New("R2 erişim bilgisi yok")
	}
	r2.HTTP = &http.Client{Timeout: backupTimeout}
	store, err := objstore.New(*r2)
	if err != nil {
		return err
	}
	return backup.Run(ctx, backup.Config{Dir: dir, Recipient: recipient, Store: store, Log: log})
}
