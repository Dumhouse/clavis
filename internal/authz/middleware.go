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

// Middleware enforces that every route has a declaration and that the caller
// holds its permission. It matches the concrete URL against declared patterns,
// so it does not depend on chi having run route matching yet (chi's global
// middleware runs before routeHTTP). Unmatched paths are denied by default.
func (r *Registry) Middleware(engine *Engine, resolve ActorResolver, scopeFor ScopeResolver) func(http.Handler) http.Handler {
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
			scope := Scope{OrgID: params["org"], ProjectID: params["project"], Environment: params["env"]}
			if scopeFor != nil {
				resolved, ok := scopeFor(req, route)
				if !ok {
					// The most common cause is a wrong or misspelled org in
					// the URL: a valid token can authenticate while every
					// request 403s, which is very confusing without a hint.
					p := problem.Forbidden(fmt.Sprintf(
						"Organization %q not found or not visible to this token. Check the org slug in the URL (GET /api/v1/auth/token-info shows the org this token belongs to).",
						params["org"]))
					p.RequestID = middleware.GetReqID(req.Context())
					problem.Write(w, p)
					return
				}
				scope = resolved
			}
			decision := engine.Authorize(actor, route.Permission, scope, time.Now())
			if !decision.Allowed {
				p := problem.Forbidden(fmt.Sprintf(
					"You do not have permission to perform this action. Reason: %s%s",
					decision.Reason, describeActorScope(actor)))
				p.Code = "forbidden"
				p.RequestID = middleware.GetReqID(req.Context())
				problem.Write(w, p)
				return
			}
			next.ServeHTTP(w, req)
		})
	}
}

// describeActorScope appends the token's own scope to a denial message so the
// holder can see why the request failed and which resource their token CAN
// address. Scope values are already slugs, not internal IDs. Machine and agent
// tokens have exactly one or few bindings; user sessions may have many, so the
// hint is limited to token kinds to keep messages short.
func describeActorScope(actor Actor) string {
	if actor.Kind != SubjectMachine && actor.Kind != SubjectAgent {
		return ""
	}
	if len(actor.Bindings) == 0 {
		return " Token has no permission bindings (its role may have been deleted); every org-scoped request will be denied."
	}
	parts := make([]string, 0, len(actor.Bindings))
	for _, b := range actor.Bindings {
		s := fmt.Sprintf("org=%s", b.Scope.OrgID)
		if b.Scope.ProjectID != "" {
			s += " project=" + b.Scope.ProjectID
		}
		if b.Scope.Environment != "" {
			s += " environment=" + b.Scope.Environment
		}
		if b.Scope.Path != "" && b.Scope.Path != "/" {
			s += " path=" + b.Scope.Path
		}
		if b.Role != "" {
			s += " role=" + b.Role
		}
		if !b.ExpiresAt.IsZero() {
			s += " expires=" + b.ExpiresAt.UTC().Format(time.RFC3339)
		}
		parts = append(parts, s)
	}
	return " Token scope: " + strings.Join(parts, "; ") + ". Use GET /api/v1/auth/token-info to introspect this token."
}

// IsAPIPath reports whether p belongs to the versioned API surface.
func IsAPIPath(p string) bool {
	return strings.HasPrefix(p, "/api/")
}
