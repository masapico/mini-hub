package service_test

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/service"
)

func TestOIDCClientAdminCRUD(t *testing.T) {
	svc, store := setupWebhookTestService(t)
	defer store.Close()
	ctx := context.Background()
	if err := store.SaveGroup(ctx, &domain.Group{ID: "org-shuno", Name: "収納課"}); err != nil {
		t.Fatal(err)
	}
	input := service.OIDCClientInput{
		ID:            "hrns",
		Name:          " 人事システム ",
		RedirectURIs:  []string{"https://hub.example.lg.jp/hrns/auth/callback", " ", "https://hub.example.lg.jp/hrns/auth/callback"},
		LaunchURL:     "/hrns/",
		AllowedGroups: []string{"org-shuno"},
	}

	if _, err := svc.CreateOIDCClient(ctx, "alice", input); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("non-admin create err=%v", err)
	}
	if _, err := svc.ListAdminOIDCClients(ctx, "alice"); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("non-admin list err=%v", err)
	}

	created, err := svc.CreateOIDCClient(ctx, "admin", input)
	if err != nil {
		t.Fatal(err)
	}
	if created.Secret == "" || created.Client.SecretHash != "" || created.Client.Name != "人事システム" || !created.Client.Enabled || len(created.Client.RedirectURIs) != 1 {
		t.Fatalf("created=%#v", created)
	}
	stored, err := store.GetOIDCClient(ctx, "hrns")
	if err != nil {
		t.Fatal(err)
	}
	if stored.SecretHash == created.Secret || bcrypt.CompareHashAndPassword([]byte(stored.SecretHash), []byte(created.Secret)) != nil {
		t.Fatal("stored hash does not match the issued secret")
	}
	if _, err := svc.CreateOIDCClient(ctx, "admin", input); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("duplicate err=%v", err)
	}

	list, err := svc.ListAdminOIDCClients(ctx, "admin")
	if err != nil || len(list) != 1 || list[0].SecretHash != "" {
		t.Fatalf("list=%#v err=%v", list, err)
	}

	disabled := false
	input.Enabled = &disabled
	input.Name = ""
	updated, err := svc.UpdateOIDCClient(ctx, "admin", "hrns", input)
	if err != nil || updated.Enabled || updated.Name != "hrns" || updated.SecretHash != "" {
		t.Fatalf("updated=%#v err=%v", updated, err)
	}
	input.ID = "other"
	if _, err := svc.UpdateOIDCClient(ctx, "admin", "hrns", input); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("rename err=%v", err)
	}

	regenerated, err := svc.RegenerateOIDCClientSecret(ctx, "admin", "hrns")
	if err != nil || regenerated.Secret == created.Secret {
		t.Fatalf("regenerated=%#v err=%v", regenerated, err)
	}
	stored, _ = store.GetOIDCClient(ctx, "hrns")
	if bcrypt.CompareHashAndPassword([]byte(stored.SecretHash), []byte(created.Secret)) == nil {
		t.Fatal("old secret still valid")
	}
	if bcrypt.CompareHashAndPassword([]byte(stored.SecretHash), []byte(regenerated.Secret)) != nil {
		t.Fatal("new secret rejected")
	}

	if err := svc.DeleteOIDCClient(ctx, "alice", "hrns"); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("non-admin delete err=%v", err)
	}
	if err := svc.DeleteOIDCClient(ctx, "admin", "hrns"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetAdminOIDCClient(ctx, "admin", "hrns"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("get deleted err=%v", err)
	}
	if err := svc.DeleteOIDCClient(ctx, "admin", "hrns"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("delete twice err=%v", err)
	}
}

func TestOIDCClientInputValidation(t *testing.T) {
	svc, store := setupWebhookTestService(t)
	defer store.Close()
	ctx := context.Background()
	valid := func() service.OIDCClientInput {
		return service.OIDCClientInput{ID: "app", RedirectURIs: []string{"https://apps.example.lg.jp/cb"}}
	}
	cases := map[string]func(*service.OIDCClientInput){
		"bad id":            func(in *service.OIDCClientInput) { in.ID = "../app" },
		"no redirect":       func(in *service.OIDCClientInput) { in.RedirectURIs = nil },
		"relative redirect": func(in *service.OIDCClientInput) { in.RedirectURIs = []string{"/cb"} },
		"http redirect":     func(in *service.OIDCClientInput) { in.RedirectURIs = []string{"http://apps.example.lg.jp/cb"} },
		"fragment":          func(in *service.OIDCClientInput) { in.RedirectURIs = []string{"https://apps.example.lg.jp/cb#x"} },
		"bad logout":        func(in *service.OIDCClientInput) { in.PostLogoutRedirectURIs = []string{"javascript:alert(1)"} },
		"bad launch":        func(in *service.OIDCClientInput) { in.LaunchURL = "//evil.example/" },
		"unknown group":     func(in *service.OIDCClientInput) { in.AllowedGroups = []string{"nobody"} },
		"bad group":         func(in *service.OIDCClientInput) { in.AllowedGroups = []string{"収納課"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			in := valid()
			mutate(&in)
			if _, err := svc.CreateOIDCClient(ctx, "admin", in); !errors.Is(err, service.ErrInvalid) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	if list, _ := store.ListOIDCClients(ctx); len(list) != 0 {
		t.Fatalf("invalid input stored: %#v", list)
	}
}
