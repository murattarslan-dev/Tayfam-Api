// Package backup turns the nightly database dumps into one encrypted object
// in the environment's private bucket (ADR-0052).
//
// The archive is encrypted to an age public key; the private key is not in
// the cluster's workloads or in the bucket, so whoever holds the storage
// token cannot read a backup.
package backup

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/objstore"
)

const (
	// KeepDays is how long a backup is kept (ADR-0006: 30 days).
	KeepDays = 30
	// sweepDays is how far behind KeepDays a run still deletes, so missed
	// runs leave nothing behind. Keys are derived from the date; the bucket
	// is never listed.
	sweepDays = 60

	contentType = "application/octet-stream"
)

// databases are the dumps a complete backup has: <name>.dump each.
var databases = []string{"identity", "core", "chat"}

// Store is the part of objstore.Client a backup needs.
type Store interface {
	Put(ctx context.Context, key, contentType string, size int64, body io.Reader) error
	Head(ctx context.Context, key string) (objstore.Object, error)
	Delete(ctx context.Context, key string) error
}

// Config configures Run.
type Config struct {
	// Dir holds the dumps; the encrypted archive is written here too.
	Dir string
	// Recipient is the age public key (age1...).
	Recipient string
	Store     Store
	Log       *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Key is the object of the day t falls on in Istanbul. A second run on the
// same day replaces that day's backup.
func Key(t time.Time) (string, error) {
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		return "", fmt.Errorf("saat dilimi: %w", err)
	}
	return "yedek/tayfam-" + t.In(loc).Format(time.DateOnly) + ".tar.age", nil
}

// Run encrypts and uploads the dumps, checks the stored size and then
// deletes expired backups. Nothing is deleted when the upload fails.
func Run(ctx context.Context, c Config) (err error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	t := now()
	key, err := Key(t)
	if err != nil {
		return err
	}
	recipients, err := age.ParseRecipients(strings.NewReader(c.Recipient)) //nolint:staticcheck // prod sops anahtarı X25519; kuantum sonrası türe geçiş ayrı iştir
	if err != nil || len(recipients) != 1 {
		return errors.New("BACKUP_AGE_RECIPIENT geçerli bir age açık anahtarı değil")
	}
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return fmt.Errorf("yedek dizini: %w", err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	name := filepath.Base(key)
	f, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("arşiv açılamadı: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close(), root.Remove(name)) }()
	if err := writeArchive(f, root, recipients[0], t); err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return fmt.Errorf("arşiv boyutu: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("arşiv başa alınamadı: %w", err)
	}
	if err := c.Store.Put(ctx, key, contentType, size, f); err != nil {
		return fmt.Errorf("yedek yüklenemedi: %w", err)
	}
	o, err := c.Store.Head(ctx, key)
	if err != nil {
		return fmt.Errorf("yüklenen yedek doğrulanamadı: %w", err)
	}
	if o.Size != size {
		return fmt.Errorf("yüklenen yedek eksik: %d / %d bayt", o.Size, size)
	}
	c.Log.InfoContext(ctx, "yedek yüklendi", slog.String("key", key), slog.Int64("bytes", size))

	for d := KeepDays; d < KeepDays+sweepDays; d++ {
		old, err := Key(t.AddDate(0, 0, -d))
		if err != nil {
			return err
		}
		if err := c.Store.Delete(ctx, old); err != nil {
			return fmt.Errorf("eski yedek silinemedi: %w", err)
		}
	}
	return nil
}

// writeArchive writes an encrypted tar of every dump to w. A missing or
// empty dump is an error: a partial backup never replaces a complete one.
func writeArchive(w io.Writer, root *os.Root, to age.Recipient, now time.Time) error {
	enc, err := age.Encrypt(w, to)
	if err != nil {
		return fmt.Errorf("şifreleme başlatılamadı: %w", err)
	}
	tw := tar.NewWriter(enc)
	for _, db := range databases {
		if err := addDump(tw, root, db+".dump", now); err != nil {
			return err
		}
	}
	if err := errors.Join(tw.Close(), enc.Close()); err != nil {
		return fmt.Errorf("arşiv kapatılamadı: %w", err)
	}
	return nil
}

func addDump(tw *tar.Writer, root *os.Root, name string, now time.Time) (err error) {
	f, err := root.Open(name)
	if err != nil {
		return fmt.Errorf("döküm yok: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if st.Size() == 0 {
		return fmt.Errorf("%s boş", name)
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: now}); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if _, err := io.Copy(tw, f); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
