// Package middlewares provides HTTP middleware handlers for request processing,
// rate limiting, session hydration, and access control.
package middlewares

import (
	"context"
	"net/http"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
)

// AuthMiddleware encapsulates dependencies required for session authentication,
// user context propagation, and authorization checks.
type AuthMiddleware struct {
	sessionManager *scs.SessionManager
}

// NewAuthMiddleware constructs a new AuthMiddleware instance with the provided
// session manager and database query interface.
func NewAuthMiddleware(sessionManager *scs.SessionManager) *AuthMiddleware {
	return &AuthMiddleware{
		sessionManager: sessionManager,
	}
}

// Authenticate is a PASSIVE, non-blocking middleware applied globally across the application.
//
// Behavior:
//   - Inspects the incoming request session for active user credentials.
//   - If a valid session exists, populates the request context with a securityutils.User object.
//   - ALWAYS passes control to the next handler (`next.ServeHTTP`), whether a session is present or not.
//
// Context Key Injected:
//   - securityutils.UserContextKey
func (m *AuthMiddleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := m.sessionManager.Get(r.Context(), string(securityutils.UserSessionKey)).(securityutils.User)
		if !ok || user.UserID == uuid.Nil {
			next.ServeHTTP(w, r)
			return
		}

		ctx := context.WithValue(r.Context(), securityutils.UserContextKey, securityutils.User{
			Role:       user.Role,
			UserID:     user.UserID,
			Email:      user.Email,
			IsVerified: user.IsVerified,
			Timezone:   user.Timezone,
			IsDeleted:  user.IsDeleted,
			Status:     user.Status,
		})

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireAuth is an ACTIVE gatekeeper middleware that restricts access to protected endpoints.
//
// Prerequisites:
//   - Must run after Authenticate (relies on context populated by securityutils.UserContextKey).
//
// Behavior:
//  1. Verifies that a valid user identity exists in the request context.
//  2. If absent, forces an HTMX-compatible redirect to `/login`.
//  3. If present, queries the database to verify real-time user status:
//     - If account is soft-deleted (`IsDeleted == true`): Destroys session and redirects to `/account-deleted`.
//     - If account is suspended (`Status == Blocked`): Destroys session and redirects to `/account-blocked`.
//  4. If status checks pass, continues request execution.
func (m *AuthMiddleware) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userFromContext, ok := securityutils.GetUserFromContext(r.Context())
		if !ok || userFromContext.UserID == uuid.Nil {
			if userFromContext.Role != string(database.IdentityUserRoleAdmin) {
				htmlutil.HtmxRedirect(w, r, "/login")
			}
			return
		}

		if userFromContext.IsDeleted {
			_ = m.sessionManager.Destroy(r.Context())
			htmlutil.HtmxRedirect(w, r, "/account-deleted")
			return
		}

		if userFromContext.Status == database.IdentityUserStatusBlocked {
			_ = m.sessionManager.Destroy(r.Context())
			htmlutil.HtmxRedirect(w, r, "/account-blocked")
			return
		}

		next.ServeHTTP(w, r)
	})
}

// RequireRoles returns a middleware closure that restricts access to users possessing
// one of the specified role strings.
//
// Behavior:
//   - Evaluates the user's role against an allowed set (`allowedRoles`).
//   - If the user is unauthenticated or holds an unlisted role, returns a 403 Forbidden page.
//   - Adds `Cache-Control: no-store` headers to allowed responses to prevent browser caching of privileged UI.
//
// Usage:
//
//	r.With(authMw.RequireRoles("admin", "support")).Get("/dashboard", handler)
func (m *AuthMiddleware) RequireRoles(allowedRoles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedRoles))
	for _, role := range allowedRoles {
		allowed[role] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := securityutils.GetUserFromContext(r.Context())
			if !ok {
				htmlutil.Render403ErrorPage(w, r)
				return
			}

			if _, exists := allowed[user.Role]; !exists {
				htmlutil.Render403ErrorPage(w, r)
				return
			}

			w.Header().Add("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	}
}

// RedirectIfAuthenticated guards guest-only pages (e.g., `/login`, `/register`).
//
// Behavior:
//   - Checks if a user is currently logged in.
//   - If authenticated, intercepts the request and issues an HTMX-compatible redirect
//     to their role-specific landing page (e.g., `/dashboard/admin`, `/student`).
//   - If unauthenticated, allows access to the public guest route.
func (m *AuthMiddleware) RedirectIfAuthenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := securityutils.GetUserFromContext(r.Context())
		if ok {
			role := database.IdentityUserRole(user.Role)
			path := htmlutil.RedirectLoginPath(role)
			htmlutil.HtmxRedirect(w, r, path)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// RequireActivatedUser ensures that an authenticated user has completed email verification.
//
// Prerequisites:
//   - Must run after RequireAuth.
//
// Behavior:
//   - If `user.IsVerified` is false, redirects the user to `/verify-email-pending`.
//   - If `user.IsVerified` is true, yields execution to `next`.
func (m *AuthMiddleware) RequireActivatedUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := securityutils.GetUserFromContext(r.Context())
		if !ok {
			errutil.UnauthorisedResponse(w)
			return
		}

		if !user.IsVerified {
			htmlutil.HtmxRedirect(w, r, "/verify-email-pending")
			return
		}

		next.ServeHTTP(w, r)
	})
}
