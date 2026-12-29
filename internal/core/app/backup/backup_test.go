package backup

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/objstore/objstoretest"
)

// 02:00 in Istanbul is still the previous day in UTC.
var night = time.Date(2026, 12, 29, 23, 0, 0, 0, time.UTC)

const todayKey = "yedek/tayfam-2026-12-30.tar.age"

func setup(t *testing.T) (*objstoretest.Server, Config, *age.X25519Identity) {
	t.Helper()
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // prod'un sops anahtarı bu türdedir
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, db := range databases {
		if err := os.WriteFile(filepath.Join(dir, db+".dump"), []byte("döküm "+db), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := objstoretest.New(t)
	return s, Config{
		Dir: dir, Recipient: id.Recipient().String(), Store: s.Client(t),
		Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return night },
	}, id
}

func TestRunUploadsDecryptableArchive(t *testing.T) {
	s, c, id := setup(t)
	if err := Run(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	o, ok := s.Get(todayKey)
	if !ok {
		t.Fatalf("yedek yok, anahtarlar: %v", s.Keys())
	}
	if bytes.Contains(o.Body, []byte("döküm")) {
		t.Fatal("yedek şifresiz")
	}
	r, err := age.Decrypt(bytes.NewReader(o.Body), id)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(r)
	for _, db := range databases {
		h, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name != db+".dump" || string(b) != "döküm "+db {
			t.Errorf("%s: %q", h.Name, b)
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("fazla dosya: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(c.Dir, "*.age")); len(left) != 0 {
		t.Errorf("arşiv diskte kaldı: %v", left)
	}
}

func TestRunDeletesOnlyExpired(t *testing.T) {
	s, c, _ := setup(t)
	keep := []string{"yedek/tayfam-2026-12-01.tar.age", "media/tayfam-2026-11-01.tar.age"}
	expired := []string{"yedek/tayfam-2026-11-30.tar.age", "yedek/tayfam-2026-10-15.tar.age"}
	for _, k := range append(append([]string{}, keep...), expired...) {
		s.Put(k, objstoretest.Object{Body: []byte("x")})
	}
	if err := Run(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	for _, k := range keep {
		if _, ok := s.Get(k); !ok {
			t.Errorf("%s silindi", k)
		}
	}
	for _, k := range expired {
		if _, ok := s.Get(k); ok {
			t.Errorf("%s duruyor", k)
		}
	}
}

func TestRunRefusesIncompleteBackup(t *testing.T) {
	const old = "yedek/tayfam-2026-11-30.tar.age"
	for name, breakIt := range map[string]func(*testing.T, *objstoretest.Server, *Config){
		"eksik döküm": func(t *testing.T, _ *objstoretest.Server, c *Config) {
			if err := os.Remove(filepath.Join(c.Dir, "chat.dump")); err != nil {
				t.Fatal(err)
			}
		},
		"boş döküm": func(t *testing.T, _ *objstoretest.Server, c *Config) {
			if err := os.WriteFile(filepath.Join(c.Dir, "core.dump"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"geçersiz anahtar": func(_ *testing.T, _ *objstoretest.Server, c *Config) { c.Recipient = "age1yok" },
		"depo hatası": func(_ *testing.T, s *objstoretest.Server, _ *Config) {
			s.SetFail(http.StatusInternalServerError)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, c, _ := setup(t)
			s.Put(old, objstoretest.Object{Body: []byte("x")})
			breakIt(t, s, &c)
			if err := Run(t.Context(), c); err == nil {
				t.Fatal("hata bekleniyordu")
			}
			if _, ok := s.Get(old); !ok {
				t.Error("yükleme başarısızken eski yedek silindi")
			}
			if _, ok := s.Get(todayKey); ok {
				t.Error("eksik yedek yüklendi")
			}
		})
	}
}
