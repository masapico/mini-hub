package auth_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/masapico/minihub/internal/auth"
)

func TestPasswordSprayIPRateLimit(t *testing.T) {
	manager := setup(t)
	for i := 0; i < 30; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.RemoteAddr = "198.51.100.10:12345"
		_, _, err := manager.Login(httptest.NewRecorder(), req, fmt.Sprintf("user-%d", i), "wrong")
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d expected ErrInvalidCredentials, got %v", i, err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.RemoteAddr = "198.51.100.10:12345"
	if _, _, err := manager.Login(httptest.NewRecorder(), req, "alice", "correct-password"); !errors.Is(err, auth.ErrRateLimited) {
		t.Fatalf("expected IP rate limit on 31st attempt, got %v", err)
	}
}

func TestRotateCurrentSessionAndValidateSession(t *testing.T) {
	manager := setup(t)
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	loginReq.RemoteAddr = "192.0.2.5:1234"
	loginRec := httptest.NewRecorder()
	_, oldCSRF, err := manager.Login(loginRec, loginReq, "alice", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	oldCookie := loginRec.Result().Cookies()[0]

	oldReq := httptest.NewRequest(http.MethodPut, "/api/me/password", nil)
	oldReq.AddCookie(oldCookie)
	info, err := manager.Session(oldReq)
	if err != nil || info.Hash == "" || info.ExpiresAt.IsZero() {
		t.Fatalf("unexpected SessionInfo: %+v err=%v", info, err)
	}
	if !manager.ValidateSession(context.Background(), info.Hash) {
		t.Fatal("expected active session hash to be valid")
	}

	rotateRec := httptest.NewRecorder()
	newCSRF, err := manager.RotateCurrentSession(rotateRec, oldReq, 0)
	if err != nil {
		t.Fatal(err)
	}
	if newCSRF == "" || newCSRF == oldCSRF {
		t.Fatalf("expected rotated CSRF token, old=%q new=%q", oldCSRF, newCSRF)
	}
	newCookie := rotateRec.Result().Cookies()[0]
	if newCookie.Value == oldCookie.Value {
		t.Fatal("expected rotated session cookie value")
	}
	if manager.ValidateSession(context.Background(), info.Hash) {
		t.Fatal("old session hash remained valid after rotation")
	}

	newReq := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	newReq.AddCookie(newCookie)
	if manager.SessionHash(newReq) == info.Hash {
		t.Fatal("new session hash equals old hash")
	}
	if !manager.ValidateSession(context.Background(), manager.SessionHash(newReq)) {
		t.Fatal("expected rotated session hash to be valid")
	}
	if manager.ValidateSession(context.Background(), "nonexistent") {
		t.Fatal("unexpected valid result for nonexistent hash")
	}
	_ = time.Now()
}
