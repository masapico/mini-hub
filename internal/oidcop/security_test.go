package oidcop_test

import (
	"net/url"
	"testing"
)

func TestPromptNoneAndLoginCombinationRejected(t *testing.T) {
	h := newHarness(t, nil)
	params := h.authorizeParams()
	params.Set("prompt", "none login")
	loc := location(t, h.get(h.browser, "/hub/oidc/authorize?"+params.Encode()))
	u, err := url.Parse(loc)
	if err != nil || u.Query().Get("error") != "invalid_request" {
		t.Fatalf("expected invalid_request for prompt=none login, got %q (err=%v)", loc, err)
	}
}
