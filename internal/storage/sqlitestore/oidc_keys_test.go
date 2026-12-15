package sqlitestore

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/masapico/minihub/internal/domain"
)

func TestUpgradeV8AddsOIDCKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.SaveUser(ctx, &domain.User{ID: "u1", Name: "U1", Role: domain.RoleUser, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.write.Exec("DROP TABLE oidc_keys; PRAGMA user_version=8"); err != nil {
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
	if u, err := s.GetUser(ctx, "u1"); err != nil || u.Name != "U1" {
		t.Fatalf("user lost in upgrade: %#v %v", u, err)
	}
	keys, err := s.ListOIDCKeys(ctx)
	if err != nil || len(keys) != 0 {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
}

func TestOIDCKeysSurviveBackup(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "minuhub.db")
	s, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.SaveOIDCKey(ctx, &domain.OIDCKey{ID: "k1"}); err == nil {
		t.Fatal("key without private key accepted")
	}
	key := domain.OIDCKey{ID: "k1", Alg: "ES256", PrivateKeyPKCS8: []byte{1, 2, 3}, CreatedAt: time.Now().UTC()}
	if err := s.SaveOIDCKey(ctx, &key); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "backup", "minuhub.db")
	if err := CreateBackup(src, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenExisting(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	keys, err := restored.ListOIDCKeys(ctx)
	if err != nil || len(keys) != 1 || keys[0].ID != "k1" || !bytes.Equal(keys[0].PrivateKeyPKCS8, key.PrivateKeyPKCS8) || keys[0].Version != domain.Version {
		t.Fatalf("restored keys=%#v err=%v", keys, err)
	}
}
