package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/config"
	"github.com/masapico/minihub/internal/domain"
)

const (
	maxOIDCClientURIs   = 20
	maxOIDCClientURILen = 2048
	maxOIDCClientGroups = 100
)

// OIDCClientInput is the editable part of a client application. ID is used
// only when creating; Enabled defaults to true when creating.
type OIDCClientInput struct {
	ID                     string   `json:"id,omitempty"`
	Name                   string   `json:"name"`
	Description            string   `json:"description,omitempty"`
	RedirectURIs           []string `json:"redirectUris"`
	PostLogoutRedirectURIs []string `json:"postLogoutRedirectUris,omitempty"`
	LaunchURL              string   `json:"launchUrl,omitempty"`
	AllowedGroups          []string `json:"allowedGroups,omitempty"`
	Enabled                *bool    `json:"enabled,omitempty"`
}

// OIDCClientSecretResult carries a newly issued client secret. The secret is
// returned only here; minihub keeps the bcrypt hash.
type OIDCClientSecretResult struct {
	Client domain.OIDCClient `json:"client"`
	Secret string            `json:"secret"`
}

// newOIDCClientSecret returns a random client secret (32 bytes, base64url)
// and its bcrypt hash.
func newOIDCClientSecret() (secret, hash string, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", err
	}
	secret = base64.RawURLEncoding.EncodeToString(raw[:])
	h, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return "", "", err
	}
	return secret, string(h), nil
}

func publicOIDCClient(c domain.OIDCClient) domain.OIDCClient {
	c.SecretHash = ""
	return c
}

func (s *Service) ListAdminOIDCClients(ctx context.Context, actorID string) ([]domain.OIDCClient, error) {
	if err := s.RequireAdmin(ctx, actorID); err != nil {
		return nil, err
	}
	list, err := s.storage.ListOIDCClients(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i] = publicOIDCClient(list[i])
	}
	return list, nil
}

func (s *Service) GetAdminOIDCClient(ctx context.Context, actorID, id string) (*domain.OIDCClient, error) {
	if err := s.RequireAdmin(ctx, actorID); err != nil {
		return nil, err
	}
	c, err := s.oidcClient(ctx, id)
	if err != nil {
		return nil, err
	}
	out := publicOIDCClient(*c)
	return &out, nil
}

func (s *Service) oidcClient(ctx context.Context, id string) (*domain.OIDCClient, error) {
	if !config.ValidOIDCClientID(id) {
		return nil, ErrNotFound
	}
	c, err := s.storage.GetOIDCClient(ctx, id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Service) CreateOIDCClient(ctx context.Context, actorID string, in OIDCClientInput) (*OIDCClientSecretResult, error) {
	if err := s.RequireAdmin(ctx, actorID); err != nil {
		return nil, err
	}
	in.ID = strings.TrimSpace(in.ID)
	if !config.ValidOIDCClientID(in.ID) {
		return nil, fmt.Errorf("%w: クライアントIDは英数字・「_」・「-」の64文字以内で、英数字で始めてください", ErrInvalid)
	}
	now := time.Now().UTC()
	c := domain.OIDCClient{Version: domain.Version, ID: in.ID, Enabled: true, CreatedBy: actorID, CreatedAt: now, UpdatedAt: now}
	if err := s.applyOIDCClientInput(ctx, &c, in); err != nil {
		return nil, err
	}
	secret, hash, err := newOIDCClientSecret()
	if err != nil {
		return nil, err
	}
	c.SecretHash = hash
	s.oidcClientMu.Lock()
	defer s.oidcClientMu.Unlock()
	if _, err := s.storage.GetOIDCClient(ctx, c.ID); err == nil {
		return nil, fmt.Errorf("%w: クライアントID %q はすでに登録されています", ErrConflict, c.ID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := s.storage.SaveOIDCClient(ctx, &c); err != nil {
		return nil, err
	}
	return &OIDCClientSecretResult{Client: publicOIDCClient(c), Secret: secret}, nil
}

func (s *Service) UpdateOIDCClient(ctx context.Context, actorID, id string, in OIDCClientInput) (*domain.OIDCClient, error) {
	if err := s.RequireAdmin(ctx, actorID); err != nil {
		return nil, err
	}
	if in.ID != "" && in.ID != id {
		return nil, fmt.Errorf("%w: クライアントIDは変更できません", ErrInvalid)
	}
	s.oidcClientMu.Lock()
	defer s.oidcClientMu.Unlock()
	c, err := s.oidcClient(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.applyOIDCClientInput(ctx, c, in); err != nil {
		return nil, err
	}
	c.UpdatedAt = time.Now().UTC()
	if err := s.storage.SaveOIDCClient(ctx, c); err != nil {
		return nil, err
	}
	out := publicOIDCClient(*c)
	return &out, nil
}

// RegenerateOIDCClientSecret replaces the client secret. The old secret stops
// working at once.
func (s *Service) RegenerateOIDCClientSecret(ctx context.Context, actorID, id string) (*OIDCClientSecretResult, error) {
	if err := s.RequireAdmin(ctx, actorID); err != nil {
		return nil, err
	}
	secret, hash, err := newOIDCClientSecret()
	if err != nil {
		return nil, err
	}
	s.oidcClientMu.Lock()
	defer s.oidcClientMu.Unlock()
	c, err := s.oidcClient(ctx, id)
	if err != nil {
		return nil, err
	}
	c.SecretHash = hash
	c.UpdatedAt = time.Now().UTC()
	if err := s.storage.SaveOIDCClient(ctx, c); err != nil {
		return nil, err
	}
	return &OIDCClientSecretResult{Client: publicOIDCClient(*c), Secret: secret}, nil
}

func (s *Service) DeleteOIDCClient(ctx context.Context, actorID, id string) error {
	if err := s.RequireAdmin(ctx, actorID); err != nil {
		return err
	}
	s.oidcClientMu.Lock()
	defer s.oidcClientMu.Unlock()
	if _, err := s.oidcClient(ctx, id); err != nil {
		return err
	}
	return s.storage.DeleteOIDCClient(ctx, id)
}

// applyOIDCClientInput validates in and copies it into c.
func (s *Service) applyOIDCClientInput(ctx context.Context, c *domain.OIDCClient, in OIDCClientInput) error {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = c.ID
	}
	if utf8.RuneCountInString(name) > 100 {
		return fmt.Errorf("%w: 表示名は100文字以内にしてください", ErrInvalid)
	}
	description := strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(description) > 500 {
		return fmt.Errorf("%w: 説明は500文字以内にしてください", ErrInvalid)
	}
	redirects, err := cleanOIDCURIs(in.RedirectURIs, "リダイレクトURI")
	if err != nil {
		return err
	}
	if len(redirects) == 0 {
		return fmt.Errorf("%w: リダイレクトURIを1つ以上指定してください", ErrInvalid)
	}
	logouts, err := cleanOIDCURIs(in.PostLogoutRedirectURIs, "ログアウト後のリダイレクトURI")
	if err != nil {
		return err
	}
	launch := strings.TrimSpace(in.LaunchURL)
	if len(launch) > maxOIDCClientURILen {
		return fmt.Errorf("%w: 起動URLが長すぎます", ErrInvalid)
	}
	if launch != "" {
		if err := config.ValidateOIDCLaunchURL(launch); err != nil {
			return fmt.Errorf("%w: 起動URLは「/」で始まるパスか https のURLにしてください", ErrInvalid)
		}
	}
	groups := unique(in.AllowedGroups)
	if len(groups) > maxOIDCClientGroups {
		return fmt.Errorf("%w: 利用できるグループは%d個までです", ErrInvalid, maxOIDCClientGroups)
	}
	for _, g := range groups {
		if !config.ValidOIDCClientID(g) {
			return fmt.Errorf("%w: グループID %q が正しくありません", ErrInvalid, g)
		}
		if _, err := s.storage.GetGroup(ctx, g); errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: グループ %q は存在しません", ErrInvalid, g)
		} else if err != nil {
			return err
		}
	}
	c.Name = name
	c.Description = description
	c.RedirectURIs = redirects
	c.PostLogoutRedirectURIs = logouts
	c.LaunchURL = launch
	c.AllowedGroups = groups
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	return nil
}

func cleanOIDCURIs(raw []string, label string) ([]string, error) {
	var out []string
	for _, u := range raw {
		u = strings.TrimSpace(u)
		if u == "" || slices.Contains(out, u) {
			continue
		}
		if len(u) > maxOIDCClientURILen {
			return nil, fmt.Errorf("%w: %sが長すぎます", ErrInvalid, label)
		}
		if err := config.ValidateOIDCRedirectURI(u); err != nil {
			return nil, fmt.Errorf("%w: %s %q は https の絶対URL（localhost のみ http 可、#以降や認証情報なし）にしてください", ErrInvalid, label, u)
		}
		out = append(out, u)
	}
	if len(out) > maxOIDCClientURIs {
		return nil, fmt.Errorf("%w: %sは%d個までです", ErrInvalid, label, maxOIDCClientURIs)
	}
	return out, nil
}
