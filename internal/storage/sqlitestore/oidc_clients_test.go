package sqlitestore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/masapico/minihub/internal/domain"
)

func TestUpgradeV9AddsOIDCClients(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.SaveOIDCKey(ctx, &domain.OIDCKey{ID: "k1", Alg: "ES256", PrivateKeyPKCS8: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.write.Exec("DROP TABLE oidc_clients; PRAGMA user_version=9"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ver int
	if err := s.read.QueryRowContext(ctx, "PRAGMA user_version").Scan(&ver); err != nil || ver != SchemaVersion {
		t.Fatalf("version=%d err=%v", ver, err)
	}
	if keys, err := s.ListOIDCKeys(ctx); err != nil || len(keys) != 1 {
		t.Fatalf("keys lost in upgrade: %v %v", keys, err)
	}
	clients, err := s.ListOIDCClients(ctx)
	if err != nil || len(clients) != 0 {
		t.Fatalf("clients=%v err=%v", clients, err)
	}
}

func TestOIDCClientsSaveDeleteAndBackup(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "minuhub.db")
	s, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.SaveOIDCClient(ctx, &domain.OIDCClient{ID: "app"}); err == nil {
		t.Fatal("client without secret hash accepted")
	}
	if err := s.SaveOIDCClient(ctx, &domain.OIDCClient{ID: "../x", SecretHash: "h"}); err == nil {
		t.Fatal("invalid ID accepted")
	}
	now := time.Now().UTC()
	for _, id := range []string{"b-app", "a-app"} {
		c := domain.OIDCClient{ID: id, Name: id, SecretHash: "hash-" + id, RedirectURIs: []string{"https://example.test/cb"}, Enabled: true, CreatedAt: now, UpdatedAt: now}
		if err := s.SaveOIDCClient(ctx, &c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GetOIDCClient(ctx, "a-app")
	if err != nil || got.SecretHash != "hash-a-app" || got.Version != domain.Version || len(got.RedirectURIs) != 1 {
		t.Fatalf("got=%#v err=%v", got, err)
	}
	backup := filepath.Join(dir, "backup", "minuhub.db")
	if err := CreateBackup(src, backup); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOIDCClient(ctx, "b-app"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetOIDCClient(ctx, "b-app"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted client err=%v", err)
	}
	restored, err := OpenExisting(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	list, err := restored.ListOIDCClients(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "a-app" || list[1].ID != "b-app" {
		t.Fatalf("restored=%#v err=%v", list, err)
	}
}
