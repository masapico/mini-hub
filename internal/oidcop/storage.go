package oidcop

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/config"
	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/storage"
)

const (
	// authRequestTTL covers the time a person needs to type their password.
	authRequestTTL = 10 * time.Minute
	// codeTTL is the lifetime of an issued authorization code.
	codeTTL = 60 * time.Second
	// maxPendingRequests bounds memory used by unauthenticated /authorize calls.
	maxPendingRequests = 10000
	// retiredKeyGrace keeps a retired key in the JWKS so already issued
	// tokens can still be verified.
	retiredKeyGrace = 24 * time.Hour
	// ScopeGroups is accepted for clients that ask for it explicitly; the
	// groups claim is always included.
	ScopeGroups = "groups"
)

var (
	errNotFound        = errors.New("not found")
	errUnknownClient   = errors.New("unknown client")
	errUnsupported     = errors.New("not supported by minihub")
	errTooManyRequests = errors.New("too many pending authorization requests")
)

// authRequest is the in-memory state of one authorization request. It is
// always handed out by value so the library never races with updates.
type authRequest struct {
	ID        string
	CreatedAt time.Time
	Request   oidc.AuthRequest
	UserID    string
	AuthTime  time.Time
	IsDone    bool
	Code      string
	CodeAt    time.Time
}

func (a authRequest) GetID() string                      { return a.ID }
func (a authRequest) GetACR() string                     { return "" }
func (a authRequest) GetAMR() []string                   { return []string{"pwd"} }
func (a authRequest) GetAudience() []string              { return []string{a.Request.ClientID} }
func (a authRequest) GetAuthTime() time.Time             { return a.AuthTime }
func (a authRequest) GetClientID() string                { return a.Request.ClientID }
func (a authRequest) GetNonce() string                   { return a.Request.Nonce }
func (a authRequest) GetRedirectURI() string             { return a.Request.RedirectURI }
func (a authRequest) GetScopes() []string                { return slices.Clone(a.Request.Scopes) }
func (a authRequest) GetState() string                   { return a.Request.State }
func (a authRequest) GetSubject() string                 { return a.UserID }
func (a authRequest) Done() bool                         { return a.IsDone }
func (a authRequest) GetResponseType() oidc.ResponseType { return a.Request.ResponseType }
func (a authRequest) GetResponseMode() oidc.ResponseMode { return a.Request.ResponseMode }
func (a authRequest) GetCodeChallenge() *oidc.CodeChallenge {
	if a.Request.CodeChallenge == "" {
		return nil
	}
	return &oidc.CodeChallenge{Challenge: a.Request.CodeChallenge, Method: a.Request.CodeChallengeMethod}
}

type accessToken struct {
	Subject   string
	ClientID  string
	Scopes    []string
	ExpiresAt time.Time
	AuthTime  time.Time
}

type signingKey struct {
	id  string
	key *ecdsa.PrivateKey
}

func (k signingKey) SignatureAlgorithm() jose.SignatureAlgorithm { return jose.ES256 }
func (k signingKey) Key() any                                    { return k.key }
func (k signingKey) ID() string                                  { return k.id }

type publicKey struct {
	id  string
	key *ecdsa.PublicKey
}

func (k publicKey) ID() string                         { return k.id }
func (k publicKey) Algorithm() jose.SignatureAlgorithm { return jose.ES256 }
func (k publicKey) Use() string                        { return "sig" }
func (k publicKey) Key() any                           { return k.key }

// opStorage implements op.Storage. Authorization requests, codes and access
// tokens live in memory: minihub runs as a single process, and losing them on
// restart only makes a person sign in to the client application again.
type opStorage struct {
	store     storage.Storage
	basePath  string
	idTTL     time.Duration
	logger    *slog.Logger
	now       func() time.Time
	signing   signingKey
	published []publicKey
	dummyHash []byte

	mu       sync.Mutex
	requests map[string]*authRequest
	codes    map[string]string
	tokens   map[string]accessToken
}

func newStorage(ctx context.Context, store storage.Storage, cfg *config.OIDCProvider, basePath string, logger *slog.Logger) (*opStorage, error) {
	s := &opStorage{
		store:    store,
		basePath: basePath,
		idTTL:    cfg.ParsedIDTokenTTL(),
		logger:   logger,
		now:      time.Now,
		requests: map[string]*authRequest{},
		codes:    map[string]string{},
		tokens:   map[string]accessToken{},
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("minihub-unknown-client"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	s.dummyHash = dummy
	if err := s.loadKeys(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// loadKeys selects the newest active ES256 key and generates one when none
// exists. Keys are stored in SQLite so backups carry them.
func (s *opStorage) loadKeys(ctx context.Context) error {
	keys, err := s.store.ListOIDCKeys(ctx)
	if err != nil {
		return fmt.Errorf("load OIDC signing keys: %w", err)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].CreatedAt.After(keys[j].CreatedAt) })
	now := s.now()
	for _, k := range keys {
		if k.Alg != "ES256" {
			continue
		}
		parsed, err := x509.ParsePKCS8PrivateKey(k.PrivateKeyPKCS8)
		if err != nil {
			return fmt.Errorf("OIDC signing key %s is corrupt: %w", k.ID, err)
		}
		private, ok := parsed.(*ecdsa.PrivateKey)
		if !ok {
			return fmt.Errorf("OIDC signing key %s is not an ECDSA key", k.ID)
		}
		if k.RetiredAt == nil && s.signing.key == nil {
			s.signing = signingKey{id: k.ID, key: private}
		}
		if k.RetiredAt == nil || now.Sub(*k.RetiredAt) < retiredKeyGrace {
			s.published = append(s.published, publicKey{id: k.ID, key: &private.PublicKey})
		}
	}
	if s.signing.key != nil {
		return nil
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	id, err := randomID()
	if err != nil {
		return err
	}
	if err := s.store.SaveOIDCKey(ctx, &domain.OIDCKey{ID: id, Alg: "ES256", PrivateKeyPKCS8: der, CreatedAt: now.UTC()}); err != nil {
		return fmt.Errorf("save OIDC signing key: %w", err)
	}
	s.logger.Info("OIDC signing key created", "kid", id)
	s.signing = signingKey{id: id, key: private}
	s.published = append([]publicKey{{id: id, key: &private.PublicKey}}, s.published...)
	return nil
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// purgeLocked drops expired requests, codes and tokens.
func (s *opStorage) purgeLocked(now time.Time) {
	for id, req := range s.requests {
		if now.Sub(req.CreatedAt) > authRequestTTL || req.Code != "" && now.Sub(req.CodeAt) > codeTTL {
			if req.Code != "" {
				delete(s.codes, req.Code)
			}
			delete(s.requests, id)
		}
	}
	for id, t := range s.tokens {
		if !now.Before(t.ExpiresAt) {
			delete(s.tokens, id)
		}
	}
}

func (s *opStorage) CreateAuthRequest(_ context.Context, req *oidc.AuthRequest, _ string) (op.AuthRequest, error) {
	// PKCE with S256 is mandatory even for confidential clients.
	if req.CodeChallenge == "" || req.CodeChallengeMethod != oidc.CodeChallengeMethodS256 {
		return nil, oidc.ErrInvalidRequest().WithDescription("PKCE (code_challenge with code_challenge_method=S256) is required")
	}
	if req.ResponseType != oidc.ResponseTypeCode {
		return nil, oidc.ErrInvalidRequest().WithDescription("only response_type=code is supported")
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked(now)
	if len(s.requests) >= maxPendingRequests {
		return nil, oidc.ErrServerError().WithParent(errTooManyRequests)
	}
	stored := &authRequest{ID: id, CreatedAt: now, Request: *req}
	stored.Request.Scopes = slices.Clone(req.Scopes)
	s.requests[id] = stored
	return *stored, nil
}

func (s *opStorage) request(id string) (authRequest, bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	req, ok := s.requests[id]
	if !ok || now.Sub(req.CreatedAt) > authRequestTTL {
		return authRequest{}, false
	}
	return *req, true
}

func (s *opStorage) AuthRequestByID(_ context.Context, id string) (op.AuthRequest, error) {
	req, ok := s.request(id)
	if !ok {
		return nil, oidc.ErrInvalidRequest().WithDescription("authorization request expired; start again from the application").WithParent(errNotFound)
	}
	return req, nil
}

// AuthRequestByCode consumes the code: a second exchange of the same code fails.
func (s *opStorage) AuthRequestByCode(_ context.Context, code string) (op.AuthRequest, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.codes[code]
	if !ok {
		return nil, errNotFound
	}
	delete(s.codes, code)
	req, ok := s.requests[id]
	if !ok || !req.IsDone || req.Code != code || now.Sub(req.CodeAt) > codeTTL {
		return nil, errNotFound
	}
	req.Code = ""
	return *req, nil
}

func (s *opStorage) SaveAuthCode(_ context.Context, id, code string) error {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	req, ok := s.requests[id]
	if !ok || !req.IsDone || req.Code != "" {
		return errNotFound
	}
	req.Code, req.CodeAt = code, now
	s.codes[code] = id
	return nil
}

func (s *opStorage) DeleteAuthRequest(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req, ok := s.requests[id]; ok && req.Code != "" {
		delete(s.codes, req.Code)
	}
	delete(s.requests, id)
	return nil
}

// completeLogin marks a request as authenticated by userID.
func (s *opStorage) completeLogin(id, userID string, authTime time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, ok := s.requests[id]
	if !ok || req.IsDone {
		return errNotFound
	}
	req.UserID, req.AuthTime, req.IsDone = userID, authTime, true
	return nil
}

func (s *opStorage) CreateAccessToken(ctx context.Context, request op.TokenRequest) (string, time.Time, error) {
	req, ok := request.(authRequest)
	if !ok {
		return "", time.Time{}, errUnsupported
	}
	if _, err := s.activeUser(ctx, req.UserID); err != nil {
		return "", time.Time{}, err
	}
	id, err := randomID()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	exp := now.Add(s.idTTL)
	s.mu.Lock()
	s.purgeLocked(now)
	s.tokens[id] = accessToken{Subject: req.UserID, ClientID: req.GetClientID(), Scopes: req.GetScopes(), ExpiresAt: exp, AuthTime: req.AuthTime}
	s.mu.Unlock()
	s.logger.Info("audit: oidc token issued", "clientId", req.GetClientID(), "userId", req.UserID)
	return id, exp, nil
}

func (s *opStorage) CreateAccessAndRefreshTokens(context.Context, op.TokenRequest, string) (string, string, time.Time, error) {
	return "", "", time.Time{}, oidc.ErrUnsupportedGrantType().WithDescription("refresh tokens are not issued")
}

func (s *opStorage) TokenRequestByRefreshToken(context.Context, string) (op.RefreshTokenRequest, error) {
	return nil, op.ErrInvalidRefreshToken
}

func (s *opStorage) TerminateSession(context.Context, string, string) error { return nil }

func (s *opStorage) RevokeToken(_ context.Context, tokenID, _ string, clientID string) *oidc.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tokens[tokenID]; ok && t.ClientID == clientID {
		delete(s.tokens, tokenID)
	}
	return nil
}

func (s *opStorage) GetRefreshTokenInfo(context.Context, string, string) (string, string, error) {
	return "", "", op.ErrInvalidRefreshToken
}

func (s *opStorage) SigningKey(context.Context) (op.SigningKey, error) { return s.signing, nil }

func (s *opStorage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.ES256}, nil
}

func (s *opStorage) KeySet(context.Context) ([]op.Key, error) {
	keys := make([]op.Key, len(s.published))
	for i, k := range s.published {
		keys[i] = k
	}
	return keys, nil
}

// client loads an enabled client application. Clients are registered from
// the admin page, so they are read from storage on every use: a change takes
// effect at once and there is no cache to keep in step.
func (s *opStorage) client(ctx context.Context, clientID string) (*client, error) {
	if !config.ValidOIDCClientID(clientID) {
		return nil, errUnknownClient
	}
	c, err := s.store.GetOIDCClient(ctx, clientID)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errUnknownClient
	}
	if err != nil {
		return nil, err
	}
	if !c.Enabled {
		return nil, errUnknownClient
	}
	return newClient(*c, s.basePath, s.idTTL), nil
}

// clients returns the enabled client applications ordered by name.
func (s *opStorage) clients(ctx context.Context) ([]*client, error) {
	list, err := s.store.ListOIDCClients(ctx)
	if err != nil {
		return nil, err
	}
	var out []*client
	for _, c := range list {
		if c.Enabled {
			out = append(out, newClient(c, s.basePath, s.idTTL))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].cfg.Name < out[j].cfg.Name })
	return out, nil
}

func (s *opStorage) GetClientByClientID(ctx context.Context, clientID string) (op.Client, error) {
	c, err := s.client(ctx, clientID)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// AuthorizeClientIDSecret compares with bcrypt (constant time for a given
// hash) and spends the same work for unknown or disabled clients.
func (s *opStorage) AuthorizeClientIDSecret(ctx context.Context, clientID, secret string) error {
	c, err := s.client(ctx, clientID)
	if err != nil && !errors.Is(err, errUnknownClient) {
		return err
	}
	hash := s.dummyHash
	if c != nil {
		hash = []byte(c.cfg.SecretHash)
	}
	if err := bcrypt.CompareHashAndPassword(hash, []byte(secret)); err != nil || c == nil {
		return errUnknownClient
	}
	return nil
}

// activeUser loads an enabled user whose Groups are the effective groups.
func (s *opStorage) activeUser(ctx context.Context, userID string) (*domain.User, error) {
	user, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return nil, oidc.ErrAccessDenied().WithDescription("user not found").WithParent(err)
	}
	if !user.Enabled {
		return nil, oidc.ErrAccessDenied().WithDescription("user is disabled")
	}
	// Sign-in checks and the groups claim use the effective groups: roles
	// assigned to the user's organization groups count like direct ones.
	// The returned user is never saved.
	groups, err := s.store.ListGroups(ctx)
	if err != nil {
		return nil, oidc.ErrServerError().WithParent(err)
	}
	user.Groups = domain.EffectiveGroups(*user, groups)
	return user, nil
}

// fillUserinfo sets the claims minihub publishes. email is omitted for
// people without an address; minihub never verifies addresses.
func fillUserinfo(info *oidc.UserInfo, user *domain.User, scopes []string) {
	info.Subject = user.ID
	if slices.Contains(scopes, oidc.ScopeProfile) {
		info.PreferredUsername = user.ID
		info.Name = user.Name
	}
	if slices.Contains(scopes, oidc.ScopeEmail) && user.Email != "" {
		info.Email = user.Email
		info.AppendClaims("email_verified", false)
	}
	groups := user.Groups
	if groups == nil {
		groups = []string{}
	}
	info.AppendClaims("groups", slices.Clone(groups))
}

func (s *opStorage) SetUserinfoFromScopes(context.Context, *oidc.UserInfo, string, string, []string) error {
	return nil
}

func (s *opStorage) SetUserinfoFromRequest(ctx context.Context, info *oidc.UserInfo, request op.IDTokenRequest, scopes []string) error {
	user, err := s.activeUser(ctx, request.GetSubject())
	if err != nil {
		return err
	}
	fillUserinfo(info, user, scopes)
	return nil
}

func (s *opStorage) token(tokenID, subject string) (accessToken, bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tokens[tokenID]
	if !ok || !now.Before(t.ExpiresAt) || subject != "" && t.Subject != subject {
		return accessToken{}, false
	}
	return t, true
}

func (s *opStorage) SetUserinfoFromToken(ctx context.Context, info *oidc.UserInfo, tokenID, subject, _ string) error {
	t, ok := s.token(tokenID, subject)
	if !ok {
		return oidc.ErrAccessDenied().WithDescription("access token is invalid or expired")
	}
	if _, err := s.client(ctx, t.ClientID); err != nil {
		return oidc.ErrAccessDenied().WithDescription("access token is invalid or expired")
	}
	user, err := s.activeUser(ctx, t.Subject)
	if err != nil {
		return err
	}
	fillUserinfo(info, user, t.Scopes)
	return nil
}

func (s *opStorage) SetIntrospectionFromToken(ctx context.Context, resp *oidc.IntrospectionResponse, tokenID, subject, clientID string) error {
	t, ok := s.token(tokenID, subject)
	if !ok || t.ClientID != clientID {
		return nil // inactive
	}
	if _, err := s.client(ctx, t.ClientID); err != nil {
		return nil // the client was deleted or disabled
	}
	user, err := s.activeUser(ctx, t.Subject)
	if err != nil {
		return nil
	}
	info := new(oidc.UserInfo)
	fillUserinfo(info, user, t.Scopes)
	resp.SetUserInfo(info)
	resp.Active = true
	resp.Scope = t.Scopes
	resp.ClientID = t.ClientID
	resp.Expiration = oidc.FromTime(t.ExpiresAt)
	resp.AuthTime = oidc.FromTime(t.AuthTime)
	return nil
}

func (s *opStorage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}

func (s *opStorage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, errUnsupported
}

func (s *opStorage) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, errUnsupported
}

func (s *opStorage) Health(context.Context) error { return nil }

var (
	_ op.Storage                   = (*opStorage)(nil)
	_ op.CanSetUserinfoFromRequest = (*opStorage)(nil)
)
