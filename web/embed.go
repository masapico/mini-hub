package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
)

const pageCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self' ws: wss:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// SecurityHeaders adds baseline browser security headers to every response.
// Enable hsts when the deployment terminates HTTPS in front of minihub.
func SecurityHeaders(next http.Handler, hsts bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

//go:embed index.html login.html admin.html favicon.ico favicon.svg css js vendor
var files embed.FS

var pages = template.Must(template.ParseFS(files, "index.html", "login.html", "admin.html"))

type Authenticator interface {
	Authenticate(*http.Request) (string, error)
}

type handler struct {
	auth      Authenticator
	static    http.Handler
	indexPage []byte
	loginPage []byte
	adminPage []byte
	basePath  string
	settings  Options
}

type Options struct {
	BasePath               string
	OSNotificationsEnabled *bool
	AICanvasEnabled        *bool
	WorkspaceTitle         string
	LoginMessage           string
	NetworkPathMode        string
	// ResolveLoginDestination names the client application a login `next`
	// URL continues to (OpenID Provider mode), or returns "".
	ResolveLoginDestination func(next string) string
	// LoginDestination is the template value derived from it per request.
	LoginDestination string
	// IsAdmin decides whether the admin page is served to a signed-in user.
	// The page only arranges the screen; every admin API authorizes itself.
	IsAdmin func(r *http.Request, userID string) bool
}

func Handler(auth Authenticator, options ...Options) http.Handler {
	enabled := true
	settings := Options{WorkspaceTitle: "minihub", LoginMessage: "ユーザーIDとパスワードを入力してください。", NetworkPathMode: "copy", OSNotificationsEnabled: &enabled, AICanvasEnabled: &enabled}
	if len(options) > 0 {
		settings.BasePath = options[0].BasePath
		if options[0].OSNotificationsEnabled != nil {
			settings.OSNotificationsEnabled = options[0].OSNotificationsEnabled
		}
		if options[0].AICanvasEnabled != nil {
			settings.AICanvasEnabled = options[0].AICanvasEnabled
		}
		if options[0].WorkspaceTitle != "" {
			settings.WorkspaceTitle = options[0].WorkspaceTitle
		}
		if options[0].LoginMessage != "" {
			settings.LoginMessage = options[0].LoginMessage
		}
		if options[0].NetworkPathMode != "" {
			settings.NetworkPathMode = options[0].NetworkPathMode
		}
		settings.ResolveLoginDestination = options[0].ResolveLoginDestination
		settings.IsAdmin = options[0].IsAdmin
	}
	return &handler{
		basePath:  settings.BasePath,
		settings:  settings,
		auth:      auth,
		static:    http.FileServer(http.FS(files)),
		indexPage: renderPage("index.html", settings),
		loginPage: renderPage("login.html", settings),
		adminPage: renderPage("admin.html", settings),
	}
}

func renderPage(name string, data Options) []byte {
	var page bytes.Buffer
	if err := pages.ExecuteTemplate(&page, name, data); err != nil {
		panic(err)
	}
	return page.Bytes()
}

func servePage(w http.ResponseWriter, r *http.Request, page []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", pageCSP)
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write(page)
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.URL.Path == "/" || r.URL.Path == "/login" || r.URL.Path == "/login.html") && r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/":
		if _, err := h.auth.Authenticate(r); err != nil {
			http.Redirect(w, r, h.basePath+"/login", http.StatusFound)
			return
		}
		servePage(w, r, h.indexPage)
		return
	case "/login":
		destination := ""
		if h.settings.ResolveLoginDestination != nil {
			destination = h.settings.ResolveLoginDestination(r.URL.Query().Get("next"))
		}
		// A signed-in person sent here by the OpenID Provider must sign in
		// again (prompt=login or max_age), so show the form in that case.
		if _, err := h.auth.Authenticate(r); err == nil && destination == "" {
			http.Redirect(w, r, h.basePath+"/", http.StatusFound)
			return
		}
		if destination == "" {
			servePage(w, r, h.loginPage)
			return
		}
		data := h.settings
		data.LoginDestination = destination
		w.Header().Set("Cache-Control", "no-store")
		servePage(w, r, renderPage("login.html", data))
		return
	case "/index.html":
		http.Redirect(w, r, h.basePath+"/", http.StatusFound)
		return
	case "/login.html":
		http.Redirect(w, r, h.basePath+"/login", http.StatusFound)
		return
	case "/admin", "/admin.html":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		userID, err := h.auth.Authenticate(r)
		if err != nil {
			http.Redirect(w, r, h.basePath+"/login?next="+url.QueryEscape(h.basePath+"/admin"), http.StatusFound)
			return
		}
		if h.settings.IsAdmin != nil && !h.settings.IsAdmin(r, userID) {
			http.Redirect(w, r, h.basePath+"/", http.StatusFound)
			return
		}
		if r.URL.Path == "/admin.html" {
			http.Redirect(w, r, h.basePath+"/admin", http.StatusFound)
			return
		}
		servePage(w, r, h.adminPage)
		return
	}
	cleaned := path.Clean(r.URL.Path)
	if strings.HasSuffix(r.URL.Path, "/") || strings.HasSuffix(strings.ToLower(cleaned), ".html") {
		http.NotFound(w, r)
		return
	}
	if info, err := fs.Stat(files, strings.TrimPrefix(cleaned, "/")); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	h.static.ServeHTTP(w, r)
}

// Mount serves the complete application, including API and WebSocket handlers,
// below a validated, normalized base path. The proxy must preserve this path.
func Mount(basePath string, next http.Handler) http.Handler {
	if basePath == "" {
		return next
	}
	stripped := http.StripPrefix(basePath, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == basePath {
			target := basePath + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
			return
		}
		if !strings.HasPrefix(r.URL.Path, basePath+"/") {
			http.NotFound(w, r)
			return
		}
		stripped.ServeHTTP(w, r)
	})
}
