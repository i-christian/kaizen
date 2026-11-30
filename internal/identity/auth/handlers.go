package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"qlikrasen/frontend/layouts"
	"qlikrasen/frontend/pages/auth"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/google/uuid"
)

type AuthHandler struct {
	authService *AuthService
	logger      *slog.Logger
}

func NewAuthHandler(authService *AuthService, logger *slog.Logger) *AuthHandler {
	ctx, cancel := context.WithCancel(context.Background())
	authService.CreateSuperUser(ctx, cancel)

	return &AuthHandler{
		authService: authService,
		logger:      logger,
	}
}

func (h *AuthHandler) SignupPage(w http.ResponseWriter, r *http.Request) {
	userType := r.URL.Query().Get("type")

	if userType != "student" && userType != "tutor" {
		htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.RegisterSelection())
		return
	}

	htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.RegisterFormWrapper(nil, database.IdentityUserRole(userType)))
}

func (h *AuthHandler) Signup(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, errutil.ErrGenericError.Error())
		return
	}

	firstName := f.Get("first_name")
	lastName := f.Get("last_name")
	username := f.Get("username")
	email := f.Get("email")
	role := f.Get("role")
	gender := f.Get("gender")
	dobStr := f.Get("dob")
	terms := f.Get("terms")
	password := f.PasswordField("password")
	level := f.Get("level")

	f.IsValidGender("gender")
	f.Required("first_name", "username", "last_name", "password", "gender", "role")
	f.MinLength("password", 8)

	timezone := f.Get("timezone")
	if timezone == "" || len(timezone) > 49 {
		timezone = "UTC"
	}

	f.MinLength("username", 4)
	f.MaxLength("username", 15)
	f.IsValidUsername("username")

	if f.Valid() {
		isAvailable, err := h.authService.IsUsernameAvailable(r.Context(), username)
		if err != nil {
			f.Validator.AddError("generic", "Could not verify username availability at this time.")
		} else if !isAvailable {
			f.Validator.AddError("username", "This username is already taken")
		}
	}

	if terms != "true" {
		f.Validator.AddError("terms", "You must agree to the terms and conditions.")
	}

	var dob time.Time
	if dobStr != "" {
		parsedDob, err := time.Parse("2006-01-02", dobStr)
		if err != nil {
			f.Validator.AddError("dob", "Invalid date format.")
		} else {
			dob = parsedDob
		}
	}

	switch role {
	case string(database.IdentityUserRoleTutor):
		f.Required("email")
		f.IsEmail("email")
	case string(database.IdentityUserRoleStudent):
		f.Required("level")
		f.Required("email")
		f.IsEmail("email")
	default:
		f.Validator.AddError("role", "Invalid account type")
	}

	if !f.Valid() {
		htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.RegisterFormWrapper(f, database.IdentityUserRole(role)))
		return
	}

	_, err = h.authService.Register(r, email, firstName, lastName, username, gender, role, password, level, dob, timezone)
	if err != nil {
		if errors.Is(err, errutil.ErrRecordExists) {
			errutil.LogWarn(h.logger, errutil.LogDetails{
				Message: "registration attempt for existing account",
				Details: map[string]string{
					"warning": "an account with this email already exist.",
				},
			})
		} else {
			f.Validator.AddError("generic", errutil.ErrGenericError.Error())
			errutil.LogError(h.logger, errutil.LogDetails{
				Message: "Registration failed",
				Details: map[string]string{
					"error": err.Error(),
				},
			})
		}

		htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.RegisterFormWrapper(f, database.IdentityUserRole(role)))

		return
	}

	h.authService.sessionManager.Put(r.Context(), "flash", "Account successfully created!")
	h.authService.sessionManager.Put(r.Context(), "flash_type", "success")

	htmlutil.HtmxRedirect(w, r, "/login")
}

func (h *AuthHandler) ValidateUsername(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		return
	}

	username := f.Get("username")
	if username == "" {
		return
	}

	f.MinLength("username", 4)
	f.MaxLength("username", 15)
	f.IsValidUsername("username")

	if f.Valid() {
		isAvailable, err := h.authService.IsUsernameAvailable(r.Context(), username)
		if err == nil && !isAvailable {
			f.Validator.AddError("username", "This username is already taken")
		}
	}

	htmlutil.RenderComponent(w, r, nil, auth.UsernameValidationFeedback(f))
}

func (h *AuthHandler) LoginPage(w http.ResponseWriter, r *http.Request) {
	flash := h.authService.sessionManager.PopString(r.Context(), "flash")
	flashType := h.authService.sessionManager.PopString(r.Context(), "flash_type")
	socialEnabled := h.authService.sysCache.Get().SocialLoginEnabled

	htmlutil.RenderPages(
		w,
		r,
		layouts.Auth(stringutil.ProjectName(), flash, flashType),
		auth.Login(nil, socialEnabled),
	)
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	socialEnabled := h.authService.sysCache.Get().SocialLoginEnabled

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, err.Error())
		return
	}

	email := f.Get("identifier")
	password := f.PasswordField("password")
	remember := f.Get("remember") == "true"

	f.Required("identifier", "password")

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, auth.Login(f, socialEnabled))
		return
	}

	user, err := h.authService.Login(r.Context(), email, password, remember)
	if err != nil {
		if errors.Is(err, errutil.ErrAccountBlocked) {
			_ = h.authService.sessionManager.Destroy(r.Context())
			htmlutil.HtmxRedirect(w, r, "/account-blocked")
			return
		} else if errors.Is(err, errutil.ErrAcountDeleted) {
			_ = h.authService.sessionManager.Destroy(r.Context())
			htmlutil.HtmxRedirect(w, r, "/account-deleted")
			return
		}

		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "a log in failure occured",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		f.Validator.AddError("generic", errutil.ErrInvalidCredentials.Error())
		htmlutil.RenderComponent(w, r, nil, auth.Login(f, socialEnabled))

		return
	}

	targetID := uuid.NullUUID{UUID: user.UserID, Valid: true}
	audit.LogAction(h.authService.distributor, database.MessagingAuditActionTypeLoginSuccess, targetID, map[string]string{"role": string(user.Role)}, r, h.authService.Logger, user.UserID)

	redirectPath := htmlutil.RedirectLoginPath(user.Role)
	htmlutil.HtmxRedirect(w, r, redirectPath)
}

func getGoogleProfileFromCookie(r *http.Request) (email, firstName, lastName string, err error) {
	cookie, err := r.Cookie("google_profile")
	if err != nil {
		return "", "", "", err
	}

	decrypted, err := securityutils.DecryptSymmetric(cookie.Value)
	if err != nil {
		return "", "", "", err
	}

	parts := strings.Split(decrypted, "|")
	if len(parts) != 3 {
		return "", "", "", errors.New("invalid profile data structure")
	}

	return parts[0], parts[1], parts[2], nil
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Expires:  time.Unix(0, 0),
		Path:     "/",
		HttpOnly: true,
	})
}

func (h *AuthHandler) GoogleLogin(w http.ResponseWriter, r *http.Request) {
	socialEnabled := h.authService.sysCache.Get().SocialLoginEnabled

	if !socialEnabled {
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	b := make([]byte, 16)
	rand.Read(b)
	state := base64.URLEncoding.EncodeToString(b)

	http.SetCookie(w, &http.Cookie{
		Name:     "oauth_state",
		Value:    state,
		Expires:  time.Now().Add(10 * time.Minute),
		HttpOnly: true,
		Secure:   envutil.GetEnvOrFile("ENV") == "production",
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	})

	url := h.authService.googleOauth.AuthCodeURL(state)
	http.Redirect(w, r, url, http.StatusTemporaryRedirect)
}

func (h *AuthHandler) GoogleCallback(w http.ResponseWriter, r *http.Request) {
	if oauthError := r.FormValue("error"); oauthError != "" {
		clearCookie(w, "oauth_state")
		h.authService.sessionManager.Put(r.Context(), "flash", "Google login was canceled or failed.")
		h.authService.sessionManager.Put(r.Context(), "flash_type", "error")
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	stateCookie, err := r.Cookie("oauth_state")
	if err != nil {
		h.authService.sessionManager.Put(r.Context(), "flash", "Login session expired. Please try again.")
		h.authService.sessionManager.Put(r.Context(), "flash_type", "error")
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	clearCookie(w, "oauth_state")

	if r.FormValue("state") != stateCookie.Value {
		errutil.BadRequestResponse(w, "Invalid OAuth state")
		return
	}

	token, err := h.authService.googleOauth.Exchange(r.Context(), r.FormValue("code"))
	if err != nil {
		errutil.BadRequestResponse(w, "Code exchange failed")
		return
	}

	response, err := http.Get("https://www.googleapis.com/oauth2/v2/userinfo?access_token=" + token.AccessToken)
	if err != nil {
		errutil.BadRequestResponse(w, "Failed to get user info")
		return
	}
	defer response.Body.Close()

	var userInfo struct {
		Email         string `json:"email"`
		FirstName     string `json:"given_name"`
		LastName      string `json:"family_name"`
		VerifiedEmail bool   `json:"verified_email"`
	}
	json.NewDecoder(response.Body).Decode(&userInfo)

	if !userInfo.VerifiedEmail {
		h.authService.sessionManager.Put(r.Context(), "flash", "Your Google account email is not verified.")
		h.authService.sessionManager.Put(r.Context(), "flash_type", "error")
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	user, err := h.authService.queries.GetUserByIdentifier(r.Context(), sql.NullString{String: userInfo.Email, Valid: true})
	if err == nil {
		if user.Status == database.IdentityUserStatusBlocked {
			_ = h.authService.sessionManager.Destroy(r.Context())
			htmlutil.HtmxRedirect(w, r, "/account-blocked")
			return
		} else if user.IsDeleted {
			_ = h.authService.sessionManager.Destroy(r.Context())
			htmlutil.HtmxRedirect(w, r, "/account-deleted")
			return
		}

		h.authService.createSession(r.Context(), user.UserID, user.FirstName, user.Email.String, string(user.Role), user.Timezone, user.IsDeleted, true, true, user.Status)

		http.Redirect(w, r, htmlutil.RedirectLoginPath(user.Role), http.StatusTemporaryRedirect)
		return
	}

	profileStr := fmt.Sprintf("%s|%s|%s", userInfo.Email, userInfo.FirstName, userInfo.LastName)
	encryptedProfile, err := securityutils.EncryptSymmetric(profileStr)
	if err != nil {
		errutil.BadServerErrResponse(w, errutil.ErrGenericError.Error())
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "google_profile",
		Value:    encryptedProfile,
		Expires:  time.Now().Add(30 * time.Minute),
		HttpOnly: true,
		Secure:   envutil.GetEnvOrFile("ENV") == "production",
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	})

	http.Redirect(w, r, "/register/google/complete", http.StatusTemporaryRedirect)
}

func (h *AuthHandler) GetRoleFields(w http.ResponseWriter, r *http.Request) {
	role := r.URL.Query().Get("role")
	if role == "student" {
		auth.RoleFieldsStudent(nil).Render(r.Context(), w)
		return
	}

	w.Write([]byte(""))
}

var sanitizeNameRx = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// generateUniqueUsername creates a username < 10 chars and validates it against the DB.
func (h *AuthHandler) generateUniqueUsername(ctx context.Context, firstName, lastName string) string {
	fn := sanitizeNameRx.ReplaceAllString(strings.ToLower(firstName), "")
	ln := sanitizeNameRx.ReplaceAllString(strings.ToLower(lastName), "")

	var base string
	if len(fn) > 0 && len(ln) > 0 {
		base = string(fn[0]) + ln
	} else if len(fn) > 0 {
		base = fn
	} else {
		base = "user"
	}

	if len(base) > 6 {
		base = base[:6]
	}

	for i := range 1000 {
		candidate := base
		if i > 0 {
			suffix := stringutil.ConvertIntToString(i)
			if len(base)+len(suffix) > 9 {
				candidate = base[:9-len(suffix)] + suffix
			} else {
				candidate = base + suffix
			}
		}

		isAvailable, err := h.authService.IsUsernameAvailable(ctx, candidate)

		if err == nil && isAvailable {
			return candidate
		}
	}

	return fmt.Sprintf("u%d", time.Now().Unix()%10000000)[:9]
}

func (h *AuthHandler) GoogleCompleteProfilePage(w http.ResponseWriter, r *http.Request) {
	email, firstName, lastName, err := getGoogleProfileFromCookie(r)
	if err != nil || email == "" {
		http.Redirect(w, r, "/register", http.StatusTemporaryRedirect)
		return
	}

	f := form.Create()

	suggestedUsername := h.generateUniqueUsername(r.Context(), firstName, lastName)
	f.Set("username", suggestedUsername)

	htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.GoogleCompleteProfile(f, email, firstName, lastName))
}

func (h *AuthHandler) GoogleCompleteProfile(w http.ResponseWriter, r *http.Request) {
	email, firstName, lastName, err := getGoogleProfileFromCookie(r)
	if err != nil || email == "" {
		http.Redirect(w, r, "/register", http.StatusTemporaryRedirect)
		return
	}

	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Incomplete form", http.StatusBadRequest)
		return
	}

	role := f.Get("role")
	gender := f.Get("gender")
	dobStr := f.Get("dob")
	level := f.Get("level")
	username := f.Get("username")

	f.Required("role", "gender", "dob", "username")

	if role == "student" {
		f.Required("level")
	}

	f.MinLength("username", 4)
	f.MaxLength("username", 15)
	f.IsValidUsername("username")

	timezone := f.Get("timezone")
	if timezone == "" || len(timezone) > 49 {
		timezone = "UTC"
	}

	if f.Valid() {
		isAvailable, err := h.authService.IsUsernameAvailable(r.Context(), username)
		if err != nil {
			f.Validator.AddError("generic", "Could not verify username availability at this time.")
		} else if !isAvailable {
			f.Validator.AddError("username", "This username is already taken")
		}
	}

	var dob time.Time
	if dobStr != "" {
		parsedDob, err := time.Parse("2006-01-02", dobStr)
		if err != nil {
			f.Validator.AddError("dob", "Invalid date format.")
		} else {
			dob = parsedDob
		}
	}

	if !f.Valid() {
		htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.GoogleCompleteProfile(f, email, firstName, lastName))
		return
	}

	b := make([]byte, 32)
	rand.Read(b)
	randomPassword := base64.URLEncoding.EncodeToString(b)

	user, err := h.authService.RegisterOAuthUser(r, email, firstName, lastName, username, gender, role, randomPassword, level, dob, timezone)
	if err != nil {
		f.Validator.AddError("generic", "Failed to create account. Please try again.")
		htmlutil.RenderPages(w, r, layouts.Auth(stringutil.ProjectName(), "", ""), auth.GoogleCompleteProfile(f, email, firstName, lastName))

		return
	}

	clearCookie(w, "google_profile")

	if user.Status == database.IdentityUserStatusBlocked {
		_ = h.authService.sessionManager.Destroy(r.Context())
		htmlutil.HtmxRedirect(w, r, "/account-blocked")
		return
	} else if user.IsDeleted {
		_ = h.authService.sessionManager.Destroy(r.Context())
		htmlutil.HtmxRedirect(w, r, "/account-deleted")
		return
	}

	h.authService.createSession(r.Context(), user.UserID, user.FirstName, user.Email.String, string(user.Role), user.Timezone, user.IsDeleted, true, true, user.Status)

	redirectPath := htmlutil.RedirectLoginPath(user.Role)
	htmlutil.HtmxRedirect(w, r, redirectPath)
}

// LogoutConfirmHandler function renders logout confirmation modal
func (h *AuthHandler) LogoutConfirmHandler(w http.ResponseWriter, r *http.Request) {
	htmlutil.RenderComponent(w, r, h.authService.sessionManager, auth.LogoutConfirmHandler())
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())

	err := h.authService.Logout(r.Context())
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "logout process failed",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	if ok {
		targetID := uuid.NullUUID{UUID: user.UserID, Valid: true}
		audit.LogAction(h.authService.distributor, database.MessagingAuditActionTypeLogout, targetID, nil, r, h.authService.Logger, user.UserID)
	}

	htmlutil.HtmxRedirect(w, r, "/")
}

// VerifyEmailPendingPage renders the "Check your email" instruction page
func (h *AuthHandler) VerifyEmailPendingPage(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if ok && user.IsVerified {
		redirectPath := htmlutil.RedirectLoginPath(database.IdentityUserRole(user.Role))
		htmlutil.HtmxRedirect(w, r, redirectPath)

		return
	}

	htmlutil.RenderPages(w, r, layouts.Auth("Verification Check", "", ""), auth.VerificationPending())
}

// VerifyEmailHandler processes the link clicked by the user
func (h *AuthHandler) VerifyEmailHandler(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		htmlutil.HtmxRedirect(w, r, "/login")
		return
	}

	success, msg, err := h.authService.VerifyEmail(r.Context(), token)
	if err != nil {
		h.logger.Error("Verification failed", "error", err)
	}

	if success {
		_ = h.authService.sessionManager.RenewToken(r.Context())
	}

	htmlutil.RenderPages(w, r, layouts.Auth("Verification Check", "", ""), auth.VerificationResult(
		func() string {
			if success {
				return "Verified!"
			} else {
				return "Verification Failed"
			}
		}(),
		msg,
		success,
	))
}

// ResendVerificationPage renders the form
func (h *AuthHandler) ResendVerificationPage(w http.ResponseWriter, r *http.Request) {
	email := ""
	user, ok := securityutils.GetUserFromContext(r.Context())
	if ok {
		email = user.Email
	}
	htmlutil.RenderPages(w, r, layouts.Auth("Verification Check", "", ""), auth.ResendVerificationForm(email, nil))
}

// PostResendVerification handles the form submission
func (h *AuthHandler) PostResendVerification(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusBadRequest)
		return
	}
	f.Required("email")
	f.IsEmail("email")
	email := f.Get("email")

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, auth.ResendVerificationForm(email, f))
		return
	}

	err = h.authService.ResendVerification(r.Context(), email)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "Failed to resend verification",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	htmlutil.RenderComponent(w, r, nil, auth.ResendVerificationResult("If an unverified account exists for this email, a new link has been sent."))
}

// ForgotPasswordPage renders the form to request a reset link
func (h *AuthHandler) ForgotPasswordPage(w http.ResponseWriter, r *http.Request) {
	htmlutil.RenderPages(w, r, layouts.Auth("Forget Password", "", ""), auth.ForgotPasswordForm(nil))
}

// PostForgotPassword handles the submission of the email
func (h *AuthHandler) PostForgotPassword(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusBadRequest)

		return
	}

	f.Required("email")
	f.IsEmail("email")
	email := f.Get("email")

	if !f.Valid() {
		htmlutil.RenderPages(w, r, layouts.Auth("Forget Password", "", ""), auth.ForgotPasswordForm(f))
		return
	}

	err = h.authService.RequestPasswordReset(r.Context(), email)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "Failed to request password reset",
			Details: map[string]string{"error": err.Error()},
		})
		f.Validator.AddError("generic", errutil.ErrUnexpectedError.Error())
		htmlutil.RenderPages(w, r, layouts.Auth("Forget Password", "", ""), auth.ForgotPasswordForm(f))
		return
	}

	msg := "If an account exists for " + email + ", you will receive a password reset link shortly."
	htmlutil.RenderComponent(w, r, h.authService.sessionManager, auth.ForgotPasswordResult(msg))
}

// ResetPasswordPage renders the form to enter a new password
func (h *AuthHandler) ResetPasswordPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		htmlutil.HtmxRedirect(w, r, "/login")
		return
	}

	htmlutil.RenderPages(w, r, layouts.Auth("Reset Password", "", ""), auth.ResetPasswordForm(token, nil))
}

// PostResetPassword handles the actual password change
func (h *AuthHandler) PostResetPassword(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Complete all fields", http.StatusBadRequest)
		return
	}

	f.Required("token", "password")
	f.MinLength("password", 8)
	f.IsValidToken("token")
	token := f.Get("token")
	password := f.PasswordField("password")

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil,
			auth.ResetPasswordForm(token, f))
		return
	}

	success, err := h.authService.ResetPassword(r.Context(), token, password)
	if err != nil || !success {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "Password reset failed",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		htmlutil.RenderComponent(w, r, nil, auth.ResetPasswordResult("Link Expired or Invalid", false, f))
		return
	}

	htmlutil.RenderComponent(w, r, nil,
		auth.ResetPasswordResult("Success!", true, nil))
}
