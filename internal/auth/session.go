package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/storage"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrRateLimited        = errors.New("too many login attempts")
)

const CookieName = "minihub_session"

type session struct {
	UserID         string
	CSRFToken      string
	ExpiresAt      time.Time
	CreatedAt      time.Time
	AuthGeneration uint64
}

func sessionFromDomain(persisted *domain.Session) session {
	return session{UserID: persisted.UserID, CSRFToken: persisted.CSRFToken, ExpiresAt: persisted.ExpiresAt, CreatedAt: persisted.CreatedAt, AuthGeneration: persisted.AuthGeneration}
}

func (s session) domain(hash string) *domain.Session {
	return &domain.Session{Version: domain.Version, TokenHash: hash, UserID: s.UserID, CSRFToken: s.CSRFToken, ExpiresAt: s.ExpiresAt, CreatedAt: s.CreatedAt, AuthGeneration: s.AuthGeneration}
}

// SessionInfo describes the signed-in browser session for the OpenID Provider
// and long-lived connections.
type SessionInfo struct {
	UserID string
	// AuthTime is when the password was last verified for this session.
	AuthTime time.Time
	// Hash is the SHA-256 hex digest of the opaque cookie token.
	Hash string
	// ExpiresAt is when this session expires.
	ExpiresAt time.Time
}

const (
	loginPairLimit   = 5
	loginPairWindow  = time.Minute
	loginIPLimit     = 30
	loginIPWindow    = time.Minute
	loginUserLimit   = 10
	loginUserWindow  = 5 * time.Minute
	maxFailureBucket = 10000
)

type failures struct {
	Count int
	Since time.Time
}

type Manager struct {
	storage      storage.Storage
	secure       bool
	cookiePath   string
	ttl          time.Duration
	mu           sync.Mutex
	sessions     map[string]session
	failures     map[string]failures
	ipFailures   map[string]failures
	userFailures map[string]failures
	dummyHash    []byte
}

func NewManager(store storage.Storage, secureCookie bool) *Manager {
	return NewManagerWithTTL(store, secureCookie, 12*time.Hour)
}

func NewManagerWithTTL(store storage.Storage, secureCookie bool, ttl time.Duration) *Manager {
	return NewManagerWithCookiePath(store, secureCookie, ttl, "/")
}

// NewManagerWithCookiePath scopes login and logout cookies to the deployment.
func NewManagerWithCookiePath(store storage.Storage, secureCookie bool, ttl time.Duration, cookiePath string) *Manager {
	dummyHash, _ := bcrypt.GenerateFromPassword([]byte("invalid-password-placeholder"), bcrypt.DefaultCost)
	return &Manager{
		storage:      store,
		secure:       secureCookie,
		cookiePath:   cookiePath,
		ttl:          ttl,
		sessions:     make(map[string]session),
		failures:     make(map[string]failures),
		ipFailures:   make(map[string]failures),
		userFailures: make(map[string]failures),
		dummyHash:    dummyHash,
	}
}

func (m *Manager) Login(w http.ResponseWriter, r *http.Request, userID, password string) (string, string, error) {
	ip := remoteHost(r.RemoteAddr)
	key := ip + "|" + userID
	if m.rateLimited(ip, userID, key) {
		return "", "", ErrRateLimited
	}
	user, err := m.storage.GetUser(r.Context(), userID)
	passwordHash := m.dummyHash
	validUser := err == nil && user.Enabled && user.PasswordHash != ""
	if validUser {
		passwordHash = []byte(user.PasswordHash)
	}
	passwordErr := bcrypt.CompareHashAndPassword(passwordHash, []byte(password))
	if !validUser || passwordErr != nil {
		m.recordFailure(ip, userID, key)
		return "", "", ErrInvalidCredentials
	}
	token, err := randomToken()
	if err != nil {
		return "", "", err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	m.mu.Lock()
	delete(m.failures, key)
	m.pruneFailuresLocked(now)
	hash := tokenHash(token)
	current := session{UserID: user.ID, CSRFToken: csrf, ExpiresAt: now.Add(m.ttl), CreatedAt: now, AuthGeneration: user.AuthGeneration}
	if err := m.storage.SaveSession(r.Context(), current.domain(hash)); err != nil {
		m.mu.Unlock()
		return "", "", err
	}
	m.sessions[hash] = current
	m.removeExpiredLocked(now)
	m.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: token, Path: m.cookiePath, MaxAge: int(m.ttl.Seconds()), Expires: now.Add(m.ttl), HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteStrictMode})
	return user.ID, csrf, nil
}

func (m *Manager) Authenticate(r *http.Request) (string, error) {
	_, current, err := m.lookup(r)
	if err != nil {
		return "", err
	}
	return current.UserID, nil
}

// Session returns the signed-in user and the time the password was verified.
// Sessions saved before CreatedAt existed report the earliest possible time
// (expiry minus the session lifetime), which never understates their age.
func (m *Manager) Session(r *http.Request) (SessionInfo, error) {
	hash, current, err := m.lookup(r)
	if err != nil {
		return SessionInfo{}, err
	}
	authTime := current.CreatedAt
	if authTime.IsZero() {
		authTime = current.ExpiresAt.Add(-m.ttl)
	}
	return SessionInfo{UserID: current.UserID, AuthTime: authTime, Hash: hash, ExpiresAt: current.ExpiresAt}, nil
}

// SessionHash returns the hashed token of the current request cookie, or "".
func (m *Manager) SessionHash(r *http.Request) string {
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return ""
	}
	return tokenHash(cookie.Value)
}

// ValidateSession reports whether the session hash still exists, is unexpired,
// and belongs to an enabled user at the current authentication generation.
func (m *Manager) ValidateSession(ctx context.Context, hash string) bool {
	if hash == "" {
		return false
	}
	_, err := m.lookupByHash(ctx, hash)
	return err == nil
}

// RotateCurrentSession replaces the current session cookie and CSRF token
// with fresh random values while invalidating the previous session hash.
func (m *Manager) RotateCurrentSession(w http.ResponseWriter, r *http.Request, generation uint64) (string, error) {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return "", ErrInvalidCredentials
	}
	oldHash := tokenHash(cookie.Value)
	newToken, err := randomToken()
	if err != nil {
		return "", err
	}
	newCSRF, err := randomToken()
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.sessions[oldHash]
	if !ok {
		persisted, loadErr := m.storage.GetSession(r.Context(), oldHash)
		if loadErr != nil {
			return "", ErrInvalidCredentials
		}
		current = sessionFromDomain(persisted)
	}
	now := time.Now()
	newHash := tokenHash(newToken)
	next := session{
		UserID:         current.UserID,
		CSRFToken:      newCSRF,
		ExpiresAt:      now.Add(m.ttl),
		CreatedAt:      now,
		AuthGeneration: generation,
	}
	if err := m.storage.SaveSession(r.Context(), next.domain(newHash)); err != nil {
		return "", err
	}
	delete(m.sessions, oldHash)
	_ = m.storage.DeleteSession(r.Context(), oldHash)
	m.sessions[newHash] = next
	m.removeExpiredLocked(now)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    newToken,
		Path:     m.cookiePath,
		MaxAge:   int(m.ttl.Seconds()),
		Expires:  next.ExpiresAt,
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteStrictMode,
	})
	return newCSRF, nil
}

// RefreshCurrentSession keeps the password-changing browser signed in while
// every session carrying the previous authentication generation becomes invalid.
func (m *Manager) RefreshCurrentSession(r *http.Request, generation uint64) error {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return ErrInvalidCredentials
	}
	hash := tokenHash(cookie.Value)
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.sessions[hash]
	if !ok {
		persisted, loadErr := m.storage.GetSession(r.Context(), hash)
		if loadErr != nil {
			return ErrInvalidCredentials
		}
		current = sessionFromDomain(persisted)
	}
	current.AuthGeneration = generation
	if err := m.storage.SaveSession(r.Context(), current.domain(hash)); err != nil {
		return err
	}
	m.sessions[hash] = current
	return nil
}

func (m *Manager) CSRFToken(r *http.Request) (string, bool) {
	_, current, err := m.lookup(r)
	return current.CSRFToken, err == nil
}

func (m *Manager) ValidateCSRF(r *http.Request) bool {
	_, current, err := m.lookup(r)
	provided := r.Header.Get("X-CSRF-Token")
	return err == nil && current.CSRFToken != "" && len(provided) == len(current.CSRFToken) && subtle.ConstantTimeCompare([]byte(provided), []byte(current.CSRFToken)) == 1
}

func (m *Manager) Logout(w http.ResponseWriter, r *http.Request) error {
	var deleteErr error
	if cookie, err := r.Cookie(CookieName); err == nil {
		hash := tokenHash(cookie.Value)
		m.mu.Lock()
		delete(m.sessions, hash)
		deleteErr = m.storage.DeleteSession(r.Context(), hash)
		m.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: m.cookiePath, MaxAge: -1, Expires: time.Unix(1, 0), HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteStrictMode})
	return deleteErr
}

func (m *Manager) lookup(r *http.Request) (string, session, error) {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return "", session{}, ErrInvalidCredentials
	}
	hash := tokenHash(cookie.Value)
	current, err := m.lookupByHash(r.Context(), hash)
	if err != nil {
		return "", session{}, err
	}
	return hash, current, nil
}

func (m *Manager) lookupByHash(ctx context.Context, hash string) (session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.sessions[hash]
	if !ok {
		persisted, loadErr := m.storage.GetSession(ctx, hash)
		if loadErr != nil {
			if errors.Is(loadErr, os.ErrNotExist) {
				return session{}, ErrInvalidCredentials
			}
			return session{}, loadErr
		}
		current = sessionFromDomain(persisted)
		m.sessions[hash] = current
	}
	if !time.Now().Before(current.ExpiresAt) {
		delete(m.sessions, hash)
		if err := m.storage.DeleteSession(ctx, hash); err != nil {
			return session{}, err
		}
		return session{}, ErrInvalidCredentials
	}
	user, userErr := m.storage.GetUser(ctx, current.UserID)
	if userErr != nil || !user.Enabled || user.AuthGeneration != current.AuthGeneration {
		delete(m.sessions, hash)
		_ = m.storage.DeleteSession(ctx, hash)
		return session{}, ErrInvalidCredentials
	}
	return current, nil
}

func (m *Manager) rateLimited(ip, userID, key string) bool {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneFailuresLocked(now)
	if f := m.failures[key]; f.Count >= loginPairLimit && now.Sub(f.Since) < loginPairWindow {
		return true
	}
	if ip != "" {
		if f := m.ipFailures[ip]; f.Count >= loginIPLimit && now.Sub(f.Since) < loginIPWindow {
			return true
		}
	}
	if userID != "" {
		if f := m.userFailures[userID]; f.Count >= loginUserLimit && now.Sub(f.Since) < loginUserWindow {
			return true
		}
	}
	return false
}

func bumpFailure(buckets map[string]failures, key string, now time.Time, window time.Duration) {
	if key == "" {
		return
	}
	f := buckets[key]
	if f.Since.IsZero() || now.Sub(f.Since) >= window {
		f = failures{Since: now}
	}
	f.Count++
	buckets[key] = f
}

func pruneFailureMap(buckets map[string]failures, now time.Time, window time.Duration) {
	for k, f := range buckets {
		if f.Since.IsZero() || now.Sub(f.Since) >= window {
			delete(buckets, k)
		}
	}
	if len(buckets) > maxFailureBucket {
		excess := len(buckets) - maxFailureBucket
		for k := range buckets {
			delete(buckets, k)
			excess--
			if excess <= 0 {
				break
			}
		}
	}
}

func (m *Manager) pruneFailuresLocked(now time.Time) {
	pruneFailureMap(m.failures, now, loginPairWindow)
	pruneFailureMap(m.ipFailures, now, loginIPWindow)
	pruneFailureMap(m.userFailures, now, loginUserWindow)
}

func (m *Manager) recordFailure(ip, userID, key string) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	bumpFailure(m.failures, key, now, loginPairWindow)
	bumpFailure(m.ipFailures, ip, now, loginIPWindow)
	bumpFailure(m.userFailures, userID, now, loginUserWindow)
	m.pruneFailuresLocked(now)
}

func (m *Manager) removeExpiredLocked(now time.Time) {
	for token, current := range m.sessions {
		if now.After(current.ExpiresAt) {
			delete(m.sessions, token)
		}
	}
}

func randomToken() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func remoteHost(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err == nil {
		return host
	}
	return address
}

// VerifyEnabled is useful for long-lived connections after session lookup.
func (m *Manager) VerifyEnabled(ctx context.Context, userID string) bool {
	user, err := m.storage.GetUser(ctx, userID)
	return err == nil && user.Enabled
}
