package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityHeadersAndCSP(t *testing.T) {
	inner := Handler(testAuthenticator(true))
	for _, hsts := range []bool{false, true} {
		h := SecurityHeaders(inner, hsts)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d", rec.Code)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing nosniff header")
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatal("missing X-Frame-Options DENY")
		}
		if rec.Header().Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
			t.Fatal("missing Referrer-Policy header")
		}
		if rec.Header().Get("Permissions-Policy") == "" {
			t.Fatal("missing Permissions-Policy header")
		}
		csp := rec.Header().Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, directive) {
				t.Fatalf("CSP missing %q: %q", directive, csp)
			}
		}
		gotHSTS := rec.Header().Get("Strict-Transport-Security")
		if hsts && gotHSTS == "" {
			t.Fatal("expected HSTS header when enabled")
		}
		if !hsts && gotHSTS != "" {
			t.Fatalf("unexpected HSTS header when disabled: %q", gotHSTS)
		}
	}
}

func TestStaticServingBlocksIndexHTMLAndDirectories(t *testing.T) {
	h := Handler(testAuthenticator(false))

	// /index.html redirects to / rather than leaking the raw Go template.
	rec := request(t, h, "/index.html")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("/index.html status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	for _, blocked := range []string{"/js/", "/css/", "/vendor/", "/js", "/css", "/vendor"} {
		rec := request(t, h, blocked)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s expected 404, got %d", blocked, rec.Code)
		}
	}
}

func TestFrontendXSSHardening(t *testing.T) {
	h := Handler(testAuthenticator(true))
	appJS := request(t, h, "/js/app.js").Body.String()
	for _, want := range []string{
		"function copyNode(src, dst)",
		"window.sanitizeMessageHTML = sanitizeMessageHTML;",
		`"SVG", "MATH", "TEMPLATE", "NOSCRIPT"`,
		`/^language-[a-z0-9_-]{1,32}$/i`,
	} {
		if !strings.Contains(appJS, want) {
			t.Fatalf("app.js missing XSS hardening %q", want)
		}
	}
	if strings.Contains(appJS, `allowedAttrs.has(name) && !name.startsWith("data-")`) {
		t.Fatal("app.js still permits arbitrary data-* attributes")
	}

	canvasJS := request(t, h, "/js/ai-canvas.js").Body.String()
	if strings.Count(canvasJS, "window.sanitizeMessageHTML(") < 2 {
		t.Fatal("ai-canvas.js must sanitize marked.parse output in both copy and render paths")
	}

	threadsJS := request(t, h, "/js/threads.js").Body.String()
	if strings.Contains(threadsJS, "pendingCard.innerHTML") {
		t.Fatal("threads.js still assigns pendingCard.innerHTML")
	}
}
