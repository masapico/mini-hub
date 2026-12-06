package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/masapico/minihub/internal/service"
)

// The handlers below answer 404 unless minihub runs as an OpenID Provider:
// client applications only exist in provider mode.

func (a *API) getOIDCClient(w http.ResponseWriter, r *http.Request, userID, id string) {
	if !a.oidcClients {
		a.writeError(w, service.ErrNotFound)
		return
	}
	c, err := a.service.GetAdminOIDCClient(r.Context(), userID, id)
	if err != nil {
		a.writeError(w, err)
		return
	}
	a.writeJSON(w, http.StatusOK, c)
}

func (a *API) createOIDCClient(w http.ResponseWriter, r *http.Request, userID string) {
	if !a.oidcClients {
		a.writeError(w, service.ErrNotFound)
		return
	}
	var in service.OIDCClientInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		a.writeError(w, service.ErrInvalid)
		return
	}
	created, err := a.service.CreateOIDCClient(r.Context(), userID, in)
	if err != nil {
		a.writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.writeJSON(w, http.StatusCreated, created)
}

func (a *API) updateOIDCClient(w http.ResponseWriter, r *http.Request, userID, id string) {
	if !a.oidcClients {
		a.writeError(w, service.ErrNotFound)
		return
	}
	var in service.OIDCClientInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		a.writeError(w, service.ErrInvalid)
		return
	}
	updated, err := a.service.UpdateOIDCClient(r.Context(), userID, id, in)
	if err != nil {
		a.writeError(w, err)
		return
	}
	a.writeJSON(w, http.StatusOK, updated)
}

func (a *API) deleteOIDCClient(w http.ResponseWriter, r *http.Request, userID, id string) {
	if !a.oidcClients {
		a.writeError(w, service.ErrNotFound)
		return
	}
	if err := a.service.DeleteOIDCClient(r.Context(), userID, id); err != nil {
		a.writeError(w, err)
		return
	}
	a.writeJSON(w, http.StatusNoContent, nil)
}

func (a *API) regenerateOIDCClientSecret(w http.ResponseWriter, r *http.Request, userID, id string) {
	if !a.oidcClients {
		a.writeError(w, service.ErrNotFound)
		return
	}
	result, err := a.service.RegenerateOIDCClientSecret(r.Context(), userID, id)
	if err != nil {
		a.writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.writeJSON(w, http.StatusOK, result)
}
