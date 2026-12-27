package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
)

const (
	csrfCookieName = "jt_csrf"
	csrfFormField  = "csrf_token"
	csrfHeaderName = "X-CSRF-Token"
	apiHeaderName  = "X-JobTracker-Token"
)

func (s *Server) ensureCSRFCookie(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookieName); err == nil && len(c.Value) >= 32 {
		return c.Value
	}
	var buf [24]byte
	_, _ = rand.Read(buf[:])
	token := hex.EncodeToString(buf[:])
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	return token
}

func (s *Server) verifyCSRF(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}

	// Enforce same-host Origin when supplied by browsers.
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	} else if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}

	cookie, err := r.Cookie(csrfCookieName)
	if err != nil || cookie.Value == "" {
		return false
	}

	candidate := strings.TrimSpace(r.Header.Get(csrfHeaderName))
	if candidate == "" {
		_ = r.ParseForm()
		candidate = strings.TrimSpace(r.PostFormValue(csrfFormField))
	}
	if candidate == "" {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(candidate)) == 1
}

// requireCSRF wraps state-changing handlers with Origin/Referer and double-submit token validation.
func (s *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.verifyCSRF(r) {
			http.Error(w, "forbidden: invalid or missing CSRF token / origin", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// RequireAPIToken protects machine-facing API endpoints (for example, the v2 browser extension)
// using constant-time comparison against X-JobTracker-Token or Authorization: Bearer <token>.
func (s *Server) RequireAPIToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.apiToken == "" {
			http.Error(w, "API token authentication not configured", http.StatusServiceUnavailable)
			return
		}
		candidate := strings.TrimSpace(r.Header.Get(apiHeaderName))
		if candidate == "" {
			auth := strings.TrimSpace(r.Header.Get("Authorization"))
			if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
				candidate = strings.TrimSpace(auth[7:])
			}
		}
		if candidate == "" || subtle.ConstantTimeCompare([]byte(s.apiToken), []byte(candidate)) != 1 {
			http.Error(w, "unauthorized: invalid API token", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}
