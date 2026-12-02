package authz

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/dumhouse/clavis/pkg/problem"
)

type actorKey struct{}

// WithActor stores an authenticated actor on the request context.
func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFromContext retrieves the actor set by authentication middleware.
func ActorFromContext(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorKey{}).(Actor)
	return actor, ok
}

// ActorResolver extracts an actor from a request. It returns false when the
// request is unauthenticated.
type ActorResolver func(*http.Request) (Actor, bool)

// ScopeResolver maps a concrete request to an authorization scope. Returning
// false denies the request (for example when the org in the URL does not
// exist). A nil resolver uses the raw URL params.
type ScopeResolver func(*http.Request, Route) (Scope, bool)

// Denial describes one authorization denial (HTTP 403) produced by the
// middleware so operators can record it in the audit chain. Actor is the
// zero value when the path was blocked before an actor could be resolved.
type Denial struct {
	Method     string
	Path       string
	Permission Permission
	Scope      Scope
	Reason     string // route_not_declared, scope_unresolved, permission_denied
}

// DenialObserver is notified after every authorization denial. Recording is
// best-effort: implementations must not write to w or change the response.
type DenialObserver func(*http.Request, Actor, Denial)

// Middleware enforces that every route has a declaration and that the caller
// holds its permission. It matches the concrete URL against declared patterns,
// so it does not depend on chi having run route matching yet (chi's global
// middleware runs before routeHTTP). Unmatched paths are denied by default.
// An optional DenialObserver receives every 403 for audit recording.
func (r *Registry) Middleware(engine *Engine, resolve ActorResolver, scopeFor ScopeResolver, onDeny ...DenialObserver) func(http.Handler) http.Handler {
	notify := func(req *http.Request, actor Actor, d Denial) {
		for _, obs := range onDeny {
			if obs != nil {
				obs(req, actor, d)
			}
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			route, ok := r.Match(req.Method, req.URL.Path)
			if !ok {
				if r.MatchAnyMethod(req.URL.Path) {
					// The path exists but not for this method; let the router
					// produce a 405 without exposing any data.
					next.ServeHTTP(w, req)
					return
				}
				p := problem.Forbidden("this route has no permission declaration and was blocked by default")
				p.Code = "route_not_declared"
				p.RequestID = middleware.GetReqID(req.Context())
				// Attribute the denial when a principal is present; the audit
				// chain is exactly where probing of undeclared routes belongs.
				actor, _ := resolve(req)
				notify(req, actor, Denial{Method: req.Method, Path: req.URL.Path, Reason: "route_not_declared"})
				problem.Write(w, p)
				return
			}
			if route.Public {
				next.ServeHTTP(w, req)
				return
			}

			actor, ok := resolve(req)
			if !ok {
				p := problem.Unauthorized("Sign in to continue.")
				p.RequestID = middleware.GetReqID(req.Context())
				problem.Write(w, p)
				return
			}
			req = req.WithContext(WithActor(req.Context(), actor))
			if route.AuthOnly {
				next.ServeHTTP(w, req)
				return
			}

			params := PathParams(route.Pattern, req.URL.Path)
			// The denial message uses the org slug from the URL, never the
			// internal id; the observer receives the resolved scope.
			deny := func(reason string, scope Scope) {
				p := problem.Forbidden(scopeDenial(params["org"]))
				p.RequestID = middleware.GetReqID(req.Context())
				notify(req, actor, Denial{Method: req.Method, Path: req.URL.Path, Permission: route.Permission, Scope: scope, Reason: reason})
				problem.Write(w, p)
			}
			scope := Scope{OrgID: params["org"], ProjectID: params["project"], Environment: params["env"]}
			if scopeFor != nil {
				resolved, ok := scopeFor(req, route)
				if !ok {
					deny("scope_unresolved", scope)
					return
				}
				scope = resolved
			}
			if !engine.Authorize(actor, route.Permission, scope, time.Now()).Allowed {
				deny("permission_denied", scope)
				return
			}
			next.ServeHTTP(w, req)
		})
	}
}

// Use the same response for missing resources and denied permissions. A caller
// can inspect its own bindings without learning whether another scope exists.
func scopeDenial(org string) string {
	if org == "" {
		return "You do not have permission to perform this action."
	}
	return fmt.Sprintf("You do not have access to the requested resource in organization %q. Use GET /api/v1/auth/token-info to check your scope.", org)
}

// IsAPIPath reports whether p belongs to the versioned API surface.
func IsAPIPath(p string) bool {
	return strings.HasPrefix(p, "/api/")
}
