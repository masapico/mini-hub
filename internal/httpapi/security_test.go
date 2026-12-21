package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/auth"
	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/httpapi"
	"github.com/masapico/minihub/internal/service"
	"github.com/masapico/minihub/internal/storage/storetest"
)

func TestAPICacheControlNoStoreAndWebhookChannelID(t *testing.T) {
	handler, _ := setupWebhookHTTPTest(t)
	rec := request(t, handler, http.MethodGet, "/api/me", "admin", nil)
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("unexpected cache headers: %q / %q", rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"))
	}

	createRec := request(t, handler, http.MethodPost, "/api/admin/webhooks", "admin", map[string]any{
		"name":      "Bot",
		"channelId": "general",
	})
	var created struct {
		Webhook domain.Webhook `json:"webhook"`
		Token   string         `json:"token"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/"+created.Webhook.ID+"/"+created.Token, strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	deliverRec := httptest.NewRecorder()
	handler.ServeHTTP(deliverRec, req)
	if deliverRec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", deliverRec.Code, deliverRec.Body.String())
	}
	var res map[string]any
	_ = json.Unmarshal(deliverRec.Body.Bytes(), &res)
	if res["channelId"] != "general" {
		t.Fatalf("expected channelId=general, got %#v", res["channelId"])
	}
}

func TestAdminJSONBodySizeLimit(t *testing.T) {
	handler, _ := setupWebhookHTTPTest(t)
	oversized := `{"name":"` + strings.Repeat("a", 300*1024) + `","channelId":"general"}`
	for _, path := range []string{"/api/admin/webhooks", "/api/admin/ai-accounts"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(oversized))
		req.Header.Set("X-User-ID", "admin")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %s oversized expected 400, got %d", path, rec.Code)
		}
	}
}

func TestPasswordChangeRotatesSessionAndDisconnectsOnLogout(t *testing.T) {
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	_ = store.SaveUser(context.Background(), &domain.User{
		ID: "alice", Name: "Alice", Role: domain.RoleUser, Enabled: true, PasswordHash: string(hash),
	})
	svc := service.NewWithOptions(store, true, 0)
	sessions := auth.NewManager(store, false)
	var disconnected string
	handler := httpapi.New(svc, sessions, slog.New(slog.NewTextHandler(io.Discard, nil)), httpapi.WithSessionDisconnector(func(h string) {
		disconnected = h
	}))

	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"userId":"alice","password":"old-password"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	oldCookie := loginRec.Result().Cookies()[0]
	var loginBody struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginBody)

	pwReq := httptest.NewRequest(http.MethodPut, "/api/me/password", strings.NewReader(`{"currentPassword":"old-password","newPassword":"new-password"}`))
	pwReq.Header.Set("Content-Type", "application/json")
	pwReq.Header.Set("X-CSRF-Token", loginBody.CSRFToken)
	pwReq.AddCookie(oldCookie)
	pwRec := httptest.NewRecorder()
	handler.ServeHTTP(pwRec, pwReq)
	if pwRec.Code != http.StatusNoContent {
		t.Fatalf("password change failed: %d %s", pwRec.Code, pwRec.Body.String())
	}
	newCSRF := pwRec.Header().Get("X-CSRF-Token")
	if newCSRF == "" || newCSRF == loginBody.CSRFToken {
		t.Fatalf("expected rotated CSRF header, got %q", newCSRF)
	}
	newCookie := pwRec.Result().Cookies()[0]
	if newCookie.Value == oldCookie.Value {
		t.Fatal("expected rotated session cookie")
	}

	// Logout with new cookie disconnects that session hash.
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("X-CSRF-Token", newCSRF)
	logoutReq.AddCookie(newCookie)
	expectedHash := sessions.SessionHash(logoutReq)
	logoutRec := httptest.NewRecorder()
	handler.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout failed: %d %s", logoutRec.Code, logoutRec.Body.String())
	}
	if disconnected != expectedHash {
		t.Fatalf("expected disconnected session %q, got %q", expectedHash, disconnected)
	}
}
