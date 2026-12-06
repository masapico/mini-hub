package sqlitestore

import (
	"context"
	"errors"

	"github.com/masapico/minihub/internal/domain"
)

func (s *Store) GetOIDCClient(ctx context.Context, id string) (*domain.OIDCClient, error) {
	return get[domain.OIDCClient](ctx, s, "oidc_clients", id)
}

func (s *Store) ListOIDCClients(ctx context.Context) ([]domain.OIDCClient, error) {
	return list[domain.OIDCClient](ctx, s, "oidc_clients")
}

func (s *Store) SaveOIDCClient(ctx context.Context, v *domain.OIDCClient) error {
	if v == nil {
		return errors.New("OIDCClient is required")
	}
	if v.SecretHash == "" {
		return errors.New("OIDCClient secret hash is required")
	}
	if v.Version == 0 {
		v.Version = domain.Version
	}
	return s.save(ctx, "oidc_clients", v.ID, v)
}

func (s *Store) DeleteOIDCClient(ctx context.Context, id string) error {
	return s.remove(ctx, "oidc_clients", id)
}
