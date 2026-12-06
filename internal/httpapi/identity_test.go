package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/httpapi"
	"github.com/masapico/minihub/internal/service"
	"github.com/masapico/minihub/internal/storage/storetest"
)

func TestMeListsAppsForTheUsersGroups(t *testing.T) {
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []domain.User{{ID: "alice", Name: "Alice", Groups: []string{"org-shuno"}, Role: domain.RoleUser, Enabled: true}, {ID: "bob", Name: "Bob", Role: domain.RoleUser, Enabled: true}} {
		u := u
		if err := store.SaveUser(context.Background(), &u); err != nil {
			t.Fatal(err)
		}
	}
	apps := func(_ context.Context, groups []string) ([]httpapi.AppLink, error) {
		if slices.Contains(groups, "org-shuno") {
			return []httpapi.AppLink{{ID: "hrns", Name: "duckhrns", URL: "/hrns/"}}, nil
		}
		return nil, nil
	}
	handler := httpapi.New(service.New(store), httpapi.HeaderAuthenticator{}, nil, httpapi.WithApps(apps))
	var me struct {
		Apps []httpapi.AppLink `json:"apps"`
	}
	if err := json.Unmarshal(request(t, handler, http.MethodGet, "/api/me", "alice", nil).Body.Bytes(), &me); err != nil || len(me.Apps) != 1 || me.Apps[0].URL != "/hrns/" {
		t.Fatalf("alice apps=%v err=%v", me.Apps, err)
	}
	if body := request(t, handler, http.MethodGet, "/api/me", "bob", nil).Body.String(); strings.Contains(body, `"apps"`) {
		t.Fatalf("bob sees apps: %s", body)
	}
}

func TestAdminChangesAreAuditedWithoutBodies(t *testing.T) {
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	admin := domain.User{ID: "admin", Name: "Admin", Role: domain.RoleAdmin, Enabled: true}
	if err := store.SaveUser(context.Background(), &admin); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	handler := httpapi.New(service.New(store), httpapi.HeaderAuthenticator{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	created := request(t, handler, http.MethodPost, "/api/users", "admin", map[string]any{"users": []map[string]string{{"id": "carol", "name": "Carol", "password": "secret-password-1", "email": "carol@example.lg.jp"}}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	request(t, handler, http.MethodGet, "/api/users", "admin", nil)
	out := logs.String()
	if !strings.Contains(out, `"msg":"audit: admin request"`) || !strings.Contains(out, `"actorId":"admin"`) || !strings.Contains(out, `"status":201`) {
		t.Fatalf("audit log missing: %s", out)
	}
	if strings.Contains(out, "secret-password-1") || strings.Contains(out, "carol@example.lg.jp") {
		t.Fatalf("audit log leaked request body: %s", out)
	}
	if strings.Count(out, "audit: admin request") != 1 {
		t.Fatalf("read request audited: %s", out)
	}
}

func TestOIDCClientAdminHTTP(t *testing.T) {
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []domain.User{{ID: "admin", Name: "Admin", Role: domain.RoleAdmin, Enabled: true}, {ID: "bob", Name: "Bob", Role: domain.RoleUser, Enabled: true}} {
		u := u
		if err := store.SaveUser(context.Background(), &u); err != nil {
			t.Fatal(err)
		}
	}
	newClient := map[string]any{"id": "hrns", "name": "duckhrns", "redirectUris": []string{"https://hub.example/hrns/cb"}, "launchUrl": "/hrns/"}

	// Local mode: listing answers an empty list, changes are not available.
	local := httpapi.New(service.New(store), httpapi.HeaderAuthenticator{}, nil)
	if body := request(t, local, http.MethodGet, "/api/admin/oidc-clients", "admin", nil).Body.String(); strings.TrimSpace(body) != "[]" {
		t.Fatalf("local mode clients=%s", body)
	}
	if code := request(t, local, http.MethodPost, "/api/admin/oidc-clients", "admin", newClient).Code; code != http.StatusNotFound {
		t.Fatalf("local mode POST status=%d", code)
	}

	var logs bytes.Buffer
	handler := httpapi.New(service.New(store), httpapi.HeaderAuthenticator{}, slog.New(slog.NewJSONHandler(&logs, nil)), httpapi.WithOIDCClientAdmin())
	if body := request(t, handler, http.MethodGet, "/api/me", "admin", nil).Body.String(); !strings.Contains(body, `"oidcProvider":true`) {
		t.Fatalf("me=%s", body)
	}
	if body := request(t, local, http.MethodGet, "/api/me", "admin", nil).Body.String(); strings.Contains(body, "oidcProvider") {
		t.Fatalf("local me=%s", body)
	}
	if code := request(t, handler, http.MethodPost, "/api/admin/oidc-clients", "bob", newClient).Code; code != http.StatusForbidden {
		t.Fatalf("non-admin POST status=%d", code)
	}
	res := request(t, handler, http.MethodPost, "/api/admin/oidc-clients", "admin", newClient)
	if res.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", res.Code, res.Body.String())
	}
	var created service.OIDCClientSecretResult
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Secret == "" || created.Client.ID != "hrns" {
		t.Fatalf("created=%s err=%v", res.Body.String(), err)
	}
	if strings.Contains(res.Body.String(), "secretHash") || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create response=%s headers=%v", res.Body.String(), res.Header())
	}
	if code := request(t, handler, http.MethodPost, "/api/admin/oidc-clients", "admin", newClient).Code; code != http.StatusConflict {
		t.Fatalf("duplicate status=%d", code)
	}
	if code := request(t, handler, http.MethodPost, "/api/admin/oidc-clients", "admin", map[string]any{"id": "x", "redirectUris": []string{"http://evil.example/cb"}}).Code; code != http.StatusBadRequest {
		t.Fatalf("invalid status=%d", code)
	}

	if code := request(t, handler, http.MethodGet, "/api/admin/oidc-clients", "bob", nil).Code; code != http.StatusForbidden {
		t.Fatalf("non-admin list status=%d", code)
	}
	body := request(t, handler, http.MethodGet, "/api/admin/oidc-clients", "admin", nil).Body.String()
	if !strings.Contains(body, `"id":"hrns"`) || strings.Contains(strings.ToLower(body), "secret") {
		t.Fatalf("admin clients=%s", body)
	}

	update := map[string]any{"name": "人事", "redirectUris": []string{"https://hub.example/hrns/cb"}, "enabled": false}
	res = request(t, handler, http.MethodPut, "/api/admin/oidc-clients/hrns", "admin", update)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"enabled":false`) || strings.Contains(res.Body.String(), "secretHash") {
		t.Fatalf("update status=%d body=%s", res.Code, res.Body.String())
	}

	res = request(t, handler, http.MethodPost, "/api/admin/oidc-clients/hrns/regenerate-secret", "admin", nil)
	var regenerated service.OIDCClientSecretResult
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &regenerated) != nil || regenerated.Secret == "" || regenerated.Secret == created.Secret {
		t.Fatalf("regenerate status=%d body=%s", res.Code, res.Body.String())
	}

	if code := request(t, handler, http.MethodDelete, "/api/admin/oidc-clients/hrns", "bob", nil).Code; code != http.StatusForbidden {
		t.Fatalf("non-admin delete status=%d", code)
	}
	if code := request(t, handler, http.MethodDelete, "/api/admin/oidc-clients/hrns", "admin", nil).Code; code != http.StatusNoContent {
		t.Fatalf("delete status=%d", code)
	}
	if code := request(t, handler, http.MethodGet, "/api/admin/oidc-clients/hrns", "admin", nil).Code; code != http.StatusNotFound {
		t.Fatalf("get deleted status=%d", code)
	}

	out := logs.String()
	if strings.Count(out, `"msg":"audit: admin request"`) < 4 || strings.Contains(out, created.Secret) || strings.Contains(out, regenerated.Secret) {
		t.Fatalf("audit log=%s", out)
	}
}

func TestRoleGroupAssignmentAndUserAccessHTTP(t *testing.T) {
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, u := range []domain.User{
		{ID: "admin", Name: "Admin", Role: domain.RoleAdmin, Enabled: true},
		{ID: "alice", Name: "Alice", Groups: []string{"sales"}, Role: domain.RoleUser, Enabled: true},
	} {
		u := u
		if err := store.SaveUser(ctx, &u); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []domain.Group{{ID: "sales", Name: "営業"}, {ID: "crm", Name: "CRM", Kind: domain.GroupRole}} {
		g := g
		g.Version = domain.Version
		if err := store.SaveGroup(ctx, &g); err != nil {
			t.Fatal(err)
		}
	}
	apps := func(_ context.Context, groups []string) ([]httpapi.AppLink, error) {
		if slices.Contains(groups, "crm") {
			return []httpapi.AppLink{{ID: "crm", Name: "CRM", URL: "/crm/"}}, nil
		}
		return nil, nil
	}
	for _, c := range []domain.OIDCClient{
		{ID: "crm", Name: "CRM", AllowedGroups: []string{"crm"}, Enabled: true},
		{ID: "portal", Name: "Portal", Enabled: true},
		{ID: "hr", Name: "HR", AllowedGroups: []string{"hr"}, Enabled: true},
		{ID: "old", Name: "Old", Enabled: false},
	} {
		c := c
		c.SecretHash = "hash"
		if err := store.SaveOIDCClient(ctx, &c); err != nil {
			t.Fatal(err)
		}
	}
	var logs bytes.Buffer
	handler := httpapi.New(service.New(store), httpapi.HeaderAuthenticator{}, slog.New(slog.NewJSONHandler(&logs, nil)), httpapi.WithApps(apps), httpapi.WithOIDCClientAdmin())
	if res := request(t, handler, http.MethodPatch, "/api/groups/crm/groups", "alice", map[string]any{"add": []string{"sales"}}); res.Code != http.StatusForbidden {
		t.Fatalf("non-admin assignment status=%d", res.Code)
	}
	res := request(t, handler, http.MethodPatch, "/api/groups/crm/groups", "admin", map[string]any{"add": []string{"sales"}})
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"assignedGroups":[{"id":"sales","name":"営業"}]`) || !strings.Contains(res.Body.String(), `"via":["sales"]`) {
		t.Fatalf("assignment status=%d body=%s", res.Code, res.Body.String())
	}
	if !strings.Contains(logs.String(), `"path":"/api/groups/crm/groups"`) {
		t.Fatalf("assignment not audited: %s", logs.String())
	}
	var me struct {
		Apps []httpapi.AppLink `json:"apps"`
	}
	if err := json.Unmarshal(request(t, handler, http.MethodGet, "/api/me", "alice", nil).Body.Bytes(), &me); err != nil || len(me.Apps) != 1 {
		t.Fatalf("alice apps=%v err=%v", me.Apps, err)
	}
	if res := request(t, handler, http.MethodGet, "/api/users/alice/access", "alice", nil); res.Code != http.StatusForbidden {
		t.Fatalf("non-admin access status=%d", res.Code)
	}
	var access struct {
		Groups []service.GroupRef      `json:"groups"`
		Roles  []service.RoleAccess    `json:"roles"`
		Apps   []httpapi.UserAppAccess `json:"apps"`
	}
	res = request(t, handler, http.MethodGet, "/api/users/alice/access", "admin", nil)
	if err := json.Unmarshal(res.Body.Bytes(), &access); err != nil {
		t.Fatalf("access status=%d body=%s", res.Code, res.Body.String())
	}
	if len(access.Groups) != 1 || access.Groups[0].Name != "営業" || len(access.Roles) != 1 || access.Roles[0].ID != "crm" || !slices.Equal(access.Roles[0].Via, []string{"sales"}) {
		t.Fatalf("access=%+v", access)
	}
	if len(access.Apps) != 2 || access.Apps[0].ID != "crm" || !slices.Equal(access.Apps[0].Via, []string{"crm"}) || access.Apps[1].ID != "portal" || !access.Apps[1].Everyone {
		t.Fatalf("apps=%+v", access.Apps)
	}
	if res := request(t, handler, http.MethodGet, "/api/users/nobody/access", "admin", nil); res.Code != http.StatusNotFound {
		t.Fatalf("unknown user status=%d", res.Code)
	}
}
