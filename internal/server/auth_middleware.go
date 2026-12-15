package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dumhouse/clavis/internal/authn"
	"github.com/dumhouse/clavis/internal/authz"
	"github.com/dumhouse/clavis/internal/service"
	"github.com/dumhouse/clavis/pkg/problem"
)

type requestInfoKey struct{}

type requestInfo struct {
	IP        string
	UserAgent string
	RequestID string
}

func withRequestInfo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if host, _, err := net.SplitHostPort(ip); err == nil {
			ip = host
		}
		info := requestInfo{
			IP:        ip,
			UserAgent: r.UserAgent(),
			RequestID: requestID(r.Context()),
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info)))
	})
}

func metaFrom(ctx context.Context) service.AuditMeta {
	info, _ := ctx.Value(requestInfoKey{}).(requestInfo)
	return service.AuditMeta{IP: info.IP, UserAgent: info.UserAgent, RequestID: info.RequestID}
}

func (s *Server) sessionCookieName() string {
	if s.plainCookies() {
		return "clavis_session"
	}
	return "__Host-clavis_session"
}

func (s *Server) csrfCookieName() string {
	if s.plainCookies() {
		return "clavis_csrf"
	}
	return "__Host-clavis_csrf"
}

func (s *Server) cookieSecure() bool {
	// __Host- cookies require Secure; production deployments terminate TLS at
	// the server or a reverse proxy. Dev mode and plain-HTTP deployments use
	// non-prefixed, non-Secure cookies, which browsers would reject otherwise.
	return !s.plainCookies()
}

// plainCookies reports whether session cookies must be sent without the
// __Host- prefix and Secure flag. That is the case in dev mode and when the
// operator configured a plain http:// base URL on a non-loopback host (for
// example a home-lab server at http://192.168.1.10). Browsers silently drop
// Secure cookies there, so the user would be signed out immediately after
// signing in. Loopback hosts keep Secure cookies: browsers allow them on
// http://localhost.
func (s *Server) plainCookies() bool {
	return s.cfg.Server.Dev || PlainHTTPBaseURL(s.cfg.Server.BaseURL)
}

// PlainHTTPBaseURL reports whether baseURL is http:// on a non-loopback host.
func PlainHTTPBaseURL(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return false
	}
	return host != ""
}

// authenticate resolves the caller's credential. Bearer-first: an
// Authorization header, when present, is the only accepted credential — a bad
// token is a 401 downstream, never a silent fall back to the session cookie.
// This keeps audit attribution honest (the presented token's identity acts or
// the request fails) and makes token failures visible. Requests without an
// Authorization header may still authenticate with the session cookie.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
			raw := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
			switch {
			case strings.HasPrefix(raw, "clv_pat_"):
				if actor, err := s.svc.AuthenticatePersonalToken(r.Context(), raw, metaFrom(r.Context()).IP); err == nil {
					r = r.WithContext(authz.WithActor(r.Context(), actor))
				}
			case authn.IsClavisToken(raw):
				if actor, err := s.svc.AuthenticateMachineToken(r.Context(), raw, metaFrom(r.Context()).IP); err == nil {
					r = r.WithContext(authz.WithActor(r.Context(), actor))
				}
			default:
				if principal, err := s.auth.AuthenticateBearer(r.Context(), raw); err == nil {
					r = r.WithContext(authn.WithPrincipal(r.Context(), principal))
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if cookie, err := r.Cookie(s.sessionCookieName()); err == nil && cookie.Value != "" {
			principal, authErr := s.auth.Authenticate(r.Context(), cookie.Value)
			switch {
			case authErr == nil:
				r = r.WithContext(authn.WithPrincipal(r.Context(), principal))
			case !errors.Is(authErr, authn.ErrUnauthenticated):
				s.logger.Error("session authentication failed", "error", authErr, "request_id", requestID(r.Context()))
			}
		}
		next.ServeHTTP(w, r)
	})
}

var safeMethods = map[string]bool{
	http.MethodGet:     true,
	http.MethodHead:    true,
	http.MethodOptions: true,
	http.MethodTrace:   true,
}

func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if safeMethods[r.Method] {
			next.ServeHTTP(w, r)
			return
		}
		// SAML assertions are posted cross-origin by the identity provider and
		// are authenticated by their XML signature, not by a CSRF token.
		if strings.HasPrefix(r.URL.Path, "/saml/") {
			next.ServeHTTP(w, r)
			return
		}
		// Origin checking protects login/setup too, before any session exists.
		if origin := r.Header.Get("Origin"); origin != "" && !originAllowed(origin, r.Host) && !devOriginAllowed(s.cfg.Server.Dev, origin) {
			p := problem.Forbidden("Cross-origin request rejected.")
			p.Code = "csrf_origin"
			p.RequestID = requestID(r.Context())
			problem.Write(w, p)
			return
		}

		principal, ok := authn.PrincipalFromContext(r.Context())
		if !ok || principal.Via == "bearer" {
			next.ServeHTTP(w, r)
			return
		}
		header := r.Header.Get("X-CSRF-Token")
		cookie, err := r.Cookie(s.csrfCookieName())
		if err != nil || header == "" || cookie.Value == "" ||
			subtle.ConstantTimeCompare([]byte(header), []byte(cookie.Value)) != 1 ||
			!authn.ValidateCSRF(principal.Session, header) {
			p := problem.Forbidden("Missing or invalid CSRF token.")
			p.Code = "csrf_failed"
			p.RequestID = requestID(r.Context())
			problem.Write(w, p)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requestID(ctx context.Context) string {
	if info, ok := ctx.Value(requestInfoKey{}).(requestInfo); ok {
		return info.RequestID
	}
	return ""
}

// originAllowed reports whether origin matches the request host. Exposed for
// tests.
func originAllowed(origin, host string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// devOriginAllowed accepts the Vite dev server as a same-site caller. The Vite
// proxy rewrites Host to the API address, so the browser's Origin no longer
// matches r.Host even though the request originates from the dev UI. Only
// applies when the server runs with dev mode enabled.
func devOriginAllowed(dev bool, origin string) bool {
	if !dev {
		return false
	}
	switch strings.TrimSuffix(origin, "/") {
	case "http://localhost:5173", "http://127.0.0.1:5173":
		return true
	}
	return false
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isStaticRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		key := "ip:" + metaFrom(r.Context()).IP
		if actor, ok := authz.ActorFromContext(r.Context()); ok {
			key = "actor:" + actor.ID
		}
		result := s.limiter.Allow(key)
		if result.Limit > 0 {
			w.Header().Set("RateLimit-Limit", strconv.Itoa(result.Limit))
			w.Header().Set("RateLimit-Remaining", strconv.Itoa(result.Remaining))
			if reset := int(time.Until(result.Reset).Seconds()); reset > 0 {
				w.Header().Set("RateLimit-Reset", strconv.Itoa(reset))
			}
		}
		if !result.Allowed {
			p := problem.New(http.StatusTooManyRequests, "rate_limited", "Too many requests", "Try again shortly.")
			p.RequestID = requestID(r.Context())
			problem.Write(w, p)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isStaticRequest reports whether r is a read of the embedded web app or its
// assets. Those are cheap, carry no data, and throttling them leaves the UI
// blank, so the limiter only counts API and form traffic.
func isStaticRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	path := r.URL.Path
	return !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/scim/") &&
		!strings.HasPrefix(path, "/auth/") && !strings.HasPrefix(path, "/sso/") && !strings.HasPrefix(path, "/saml/")
}
