package middlewares_test

import (
	"context"
	"encoding/gob"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"

	"qlikrasen/internal/middlewares"
	"qlikrasen/internal/pkg/assert"
	"qlikrasen/internal/pkg/require"
	"qlikrasen/internal/pkg/securityutils"
)

// Register the user struct so the session manager can encode/decode it
func init() {
	gob.Register(securityutils.User{})
}

// setupSCSHelper creates a session manager and a test request that
// seeds a test user into the session, returning the active session cookie.
func setupSCSHelper(t *testing.T, sm *scs.SessionManager, user securityutils.User) *http.Cookie {
	seedHandler := sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sm.Put(r.Context(), string(securityutils.UserSessionKey), user)
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	seedHandler.ServeHTTP(rec, req)

	res := rec.Result()
	defer res.Body.Close()

	cookies := res.Cookies()
	require.NotEmpty(t, cookies, "Expected session cookie to be set")
	return cookies[0]
}

// withUserContext injects a user directly into the request context for active middleware testing
func withUserContext(r *http.Request, user securityutils.User) *http.Request {
	ctx := context.WithValue(r.Context(), securityutils.UserContextKey, user)
	return r.WithContext(ctx)
}

// isRedirectHelper checks if the response is either a standard HTTP redirect or an HTMX redirect
func isRedirectHelper(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusFound || rec.Code == http.StatusSeeOther || rec.Header().Get("HX-Redirect") != ""
}

func TestAuthMiddlewares(t *testing.T) {
	sessionManager := scs.New()
	authMw := middlewares.NewAuthMiddleware(sessionManager)

	validUser := securityutils.User{
		UserID:     uuid.New(),
		Email:      "test@user.com",
		Role:       "student",
		IsVerified: true,
	}

	unverifiedUser := securityutils.User{
		UserID:     uuid.New(),
		Email:      "unverified@user.com",
		Role:       "student",
		IsVerified: false,
	}

	t.Run("1_Authenticate_Passive", func(t *testing.T) {
		t.Run("With Valid Session", func(t *testing.T) {
			cookie := setupSCSHelper(t, sessionManager, validUser)

			var contextUser securityutils.User
			var ok bool

			nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				contextUser, ok = securityutils.GetUserFromContext(r.Context())
				w.WriteHeader(http.StatusOK)
			})

			handler := sessionManager.LoadAndSave(authMw.Authenticate(nextHandler))

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.True(t, ok)
			assert.Equal(t, validUser.UserID, contextUser.UserID)
			assert.Equal(t, validUser.Email, contextUser.Email)
		})

		t.Run("With No Session", func(t *testing.T) {
			var ok bool
			nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, ok = securityutils.GetUserFromContext(r.Context())
				w.WriteHeader(http.StatusOK)
			})

			handler := sessionManager.LoadAndSave(authMw.Authenticate(nextHandler))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.False(t, ok, "No user should be injected into context")
		})
	})

	t.Run("2_RequireAuth_Gatekeeper", func(t *testing.T) {
		nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		handler := authMw.RequireAuth(nextHandler)

		t.Run("Passes With Valid Context", func(t *testing.T) {
			req := withUserContext(httptest.NewRequest(http.MethodGet, "/", nil), validUser)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)
		})

		t.Run("Redirects Without Context", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.True(t, isRedirectHelper(rec), "Should redirect to login")
		})
	})

	t.Run("3_RequireRoles", func(t *testing.T) {
		nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		handler := authMw.RequireRoles("admin", "support")(nextHandler)

		t.Run("Allows Valid Role", func(t *testing.T) {
			adminUser := securityutils.User{UserID: uuid.New(), Role: "admin"}
			req := withUserContext(httptest.NewRequest(http.MethodGet, "/", nil), adminUser)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		})

		t.Run("Blocks Invalid Role", func(t *testing.T) {
			req := withUserContext(httptest.NewRequest(http.MethodGet, "/", nil), validUser)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusForbidden, rec.Code)
		})
	})

	t.Run("4_RedirectIfAuthenticated", func(t *testing.T) {
		nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		handler := authMw.RedirectIfAuthenticated(nextHandler)

		t.Run("Allows Guest", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/login", nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)
		})

		t.Run("Redirects Logged In User", func(t *testing.T) {
			req := withUserContext(httptest.NewRequest(http.MethodGet, "/login", nil), validUser)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.True(t, isRedirectHelper(rec), "Should redirect away from login page")
		})
	})

	t.Run("5_RequireActivatedUser", func(t *testing.T) {
		nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		handler := authMw.RequireActivatedUser(nextHandler)

		t.Run("Passes Verified User", func(t *testing.T) {
			req := withUserContext(httptest.NewRequest(http.MethodGet, "/", nil), validUser)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)
		})

		t.Run("Redirects Unverified User", func(t *testing.T) {
			req := withUserContext(httptest.NewRequest(http.MethodGet, "/", nil), unverifiedUser)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.True(t, isRedirectHelper(rec), "Should redirect to verification pending page")
		})

		t.Run("Blocks Unauthenticated User", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	})
}
