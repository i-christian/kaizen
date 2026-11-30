package settings

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"qlikrasen/frontend/layouts"
	"qlikrasen/frontend/pages/settings"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/a-h/templ"
)

type SettingsHandler struct {
	service *SettingsService
}

func NewSettingsHandler(s *SettingsService) *SettingsHandler {
	return &SettingsHandler{service: s}
}

// ProfileSettings handlers renders user settings page
func (h *SettingsHandler) ProfileSettings(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.NotPermittedResponse(w, errutil.ErrAuthRequired)
		return
	}

	currentToken := h.service.sessionManager.Token(r.Context())

	viewData, err := h.service.GetProfileViewData(r.Context(), userCtx.UserID, userCtx.Role, currentToken)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get profile view data",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": userCtx.UserID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusInternalServerError)
		return
	}

	htmlutil.RenderComponent(w, r, nil, settings.UserProfileSettingsPage(nil, viewData))
}

// ShowRevokeSessionModal renders the confirmation modal for revoking a session
func (h *SettingsHandler) ShowRevokeSessionModal(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if token == "" {
		errutil.BadRequestResponse(w, "missing session token")
		return
	}

	htmlutil.RenderComponent(w, r, nil, settings.RevokeSessionModal(token))
}

func (h *SettingsHandler) RevokeSession(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	token := r.PathValue("token")
	if token == "" {
		htmlutil.RenderHTMXError(w, r, "missing session token", http.StatusBadRequest)
		return
	}

	currentToken := h.service.sessionManager.Token(r.Context())
	if token == currentToken {
		_ = h.service.sessionManager.Destroy(r.Context())
		htmlutil.HtmxRedirect(w, r, "/login")
		return
	}

	err := h.service.RevokeSession(r.Context(), userCtx.UserID, token)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to revoke session.", http.StatusInternalServerError)
		return
	}

	updatedViewData, _ := h.service.GetProfileViewData(r.Context(), userCtx.UserID, userCtx.Role, currentToken)
	htmlutil.RenderComponent(w, r, nil, settings.RevokeSessionResponse(userCtx.Timezone, updatedViewData.ActiveSessions))
}

// UpdateUserProfile handler allows user to update their information
func (h *SettingsHandler) UpdateUserProfile(w http.ResponseWriter, r *http.Request) {
	currentToken := h.service.sessionManager.Token(r.Context())

	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, err.Error())
		return
	}

	firstName := f.Get("first_name")
	lastName := f.Get("last_name")
	phone := f.Get("phone")
	gender := f.Get("gender")
	academicLvl := f.Get("academic_level")

	version := f.Get("version")
	parsedVersion, err := stringutil.ConvertStringToInt(version)
	if err != nil {
		f.Validator.AddError("generic", "missing version number")
	}

	f.Required("first_name", "last_name", "gender")
	f.MinLength("first_name", 2)
	f.MaxLength("first_name", 30)
	f.MinLength("last_name", 2)
	f.MaxLength("last_name", 30)
	f.IsPhone("phone")
	if userCtx.Role == string(database.IdentityUserRoleStudent) {
		f.Required("academic_level")
	}

	if !f.Valid() {
		viewData, _ := h.service.GetProfileViewData(r.Context(), userCtx.UserID, userCtx.Role, currentToken)
		w.WriteHeader(http.StatusUnprocessableEntity)
		htmlutil.RenderComponent(w, r, nil, settings.PersonalInfoForm(f, viewData))
		return
	}

	err = h.service.Update(r, userCtx.UserID, firstName, lastName, gender, phone, int32(parsedVersion))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to update profile information.", http.StatusInternalServerError)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "Failed to update profile or record modified elsewhere.",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		return
	}

	if userCtx.Role == string(database.IdentityUserRoleStudent) && academicLvl != "" {
		_, err = h.service.UpdateStudentLevel(r.Context(), userCtx.UserID, academicLvl)
		if err != nil {
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "failed to update student level",
				Details: map[string]string{
					"error":   err.Error(),
					"user_id": userCtx.UserID.String(),
				},
			})
		}
	}

	updatedViewData, _ := h.service.GetProfileViewData(r.Context(), userCtx.UserID, userCtx.Role, currentToken)

	htmlutil.RenderSuccessWithContent(
		w, r,
		settings.PersonalInfoForm(nil, updatedViewData),
		"Profile updated successfully!",
	)
}

func (h *SettingsHandler) ShowChangeUsername(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	user, err := h.service.Get(r.Context(), userCtx.UserID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusInternalServerError)
		return
	}

	remainingDays := h.service.CalculateRemainingDays(user.UsernameUpdatedAt.Time)
	htmlutil.RenderComponent(w, r, nil, settings.ChangeUsernameModal(nil, string(user.Role), user.Username, remainingDays))
}

func (h *SettingsHandler) ChangeUsername(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "wrong input data")
		return
	}

	newUsername := f.Get("username")

	f.Required("username")
	f.MinLength("username", 4)
	f.MaxLength("username", 10)
	f.IsValidUsername("username")

	if f.Valid() {
		isAvailable, err := h.service.IsUsernameAvailable(r.Context(), newUsername)
		if err != nil {
			f.Validator.AddError("generic", "Could not verify username availability at this time.")
		} else if !isAvailable {
			f.Validator.AddError("username", "This username is already taken")
		}
	}

	if !f.Valid() {
		user, _ := h.service.Get(r.Context(), userCtx.UserID)
		remainingDays := h.service.CalculateRemainingDays(user.UsernameUpdatedAt.Time)
		htmlutil.RenderComponent(w, r, nil, settings.ChangeUsernameModal(f, string(user.Role), "", remainingDays))
		return
	}

	err = h.service.UpdateUsername(r.Context(), userCtx.UserID, newUsername)
	if err != nil {
		if errors.Is(err, errutil.ErrRecordExists) {
			f.Validator.AddError("username", "This username is already taken")
		} else if strings.Contains(err.Error(), "reserved") {
			f.Validator.AddError("username", "This username is reserved and cannot be used")
		} else {
			f.Validator.AddError("generic", err.Error())
		}

		user, _ := h.service.Get(r.Context(), userCtx.UserID)
		remainingDays := h.service.CalculateRemainingDays(user.UsernameUpdatedAt.Time)
		htmlutil.RenderComponent(w, r, nil, settings.ChangeUsernameModal(f, string(user.Role), "", remainingDays))

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to update user name",
			Details: map[string]string{
				"error":     err.Error(),
				"user_id":   userCtx.UserID.String(),
				"user_role": userCtx.Role,
			},
		})
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Username updated!",
		templ.Raw(fmt.Sprintf(`<p id="public-username-display" class="text-lg font-mono font-bold text-sky-600 dark:text-sky-400" hx-swap-oob="true">%s</p>`, newUsername)),
	)
}

// ShowChangePassword renders the form to change a password
func (h *SettingsHandler) ShowChangePassword(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	user, err := h.service.Get(r.Context(), userCtx.UserID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to load user data", http.StatusInternalServerError)
		return
	}

	if !user.HasLocalPassword {
		errutil.BadRequestResponse(w, "OAuth users cannot change passwords. Set a local password first.")
		return
	}

	htmlutil.RenderComponent(w, r, nil, settings.ChangePasswordPage(nil))
}

// ChangePassword processes the local password change including verification of current password
func (h *SettingsHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	user, err := h.service.Get(r.Context(), userCtx.UserID)
	if err != nil || !user.HasLocalPassword {
		errutil.BadRequestResponse(w, "Invalid user state for password change.")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, err.Error())
		return
	}

	currentPassword := f.PasswordField("current_password")
	newPassword := f.PasswordField("new_password")
	confirmPassword := f.PasswordField("confirm_password")

	f.Required("current_password", "new_password", "confirm_password")
	f.MinLength("new_password", 8)
	f.MaxLength("new_password", 72)

	if newPassword != confirmPassword {
		f.Validator.AddError("confirm_password", "Passwords do not match")
	}

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, settings.ChangePasswordPage(f))
		return
	}

	err = h.service.ChangePassword(r, userCtx.UserID, currentPassword, newPassword)
	if err != nil {
		if err == errutil.ErrInvalidCredentials {
			f.Validator.AddError("current_password", "Incorrect current password")
			htmlutil.RenderComponent(w, r, nil, settings.ChangePasswordPage(f))
			return
		}

		htmlutil.RenderHTMXError(w, r, "Failed to change password", http.StatusInternalServerError)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to change password",
			Details: map[string]string{"error": err.Error(), "user_id": userCtx.UserID.String(), "user_role": userCtx.Role},
		})
		return
	}

	w.Header().Set("HX-Redirect", "/login")
	w.WriteHeader(http.StatusOK)
}

// SetPasswordPage renders the modal for Google users to set a password
func (h *SettingsHandler) SetPasswordPage(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	user, err := h.service.Get(r.Context(), userCtx.UserID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to fetch user state", http.StatusInternalServerError)
		return
	}

	if user.HasLocalPassword {
		errutil.BadRequestResponse(w, "You already have a local password set.")
		return
	}

	htmlutil.RenderComponent(w, r, nil, settings.SetPasswordPage(nil))
}

// SetPassword processes the new password for an OAuth-only user
func (h *SettingsHandler) SetPassword(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	user, err := h.service.Get(r.Context(), userCtx.UserID)
	if err != nil || user.HasLocalPassword {
		errutil.BadRequestResponse(w, "Invalid request.")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Wrong input data")
		return
	}

	password := f.PasswordField("new_password")
	confirmPassword := f.PasswordField("confirm_password")

	f.Required("new_password", "confirm_password")
	f.MinLength("new_password", 8)
	f.MaxLength("new_password", 72)

	if password != confirmPassword {
		f.Validator.AddError("confirm_password", "Passwords do not match")
	}

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, settings.SetPasswordPage(f))
		return
	}

	err = h.service.SetLocalPassword(r, userCtx.UserID, password)
	if err != nil {
		f.Validator.AddError("generic", "Failed to set password. Please try again.")
		htmlutil.RenderComponent(w, r, nil, settings.SetPasswordPage(f))

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to set local password for google user",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": userCtx.UserID.String(),
			},
		})
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Local password set successfully!",
		templ.Raw(`<section id="security-section" hx-swap-oob="true" class="bg-white dark:bg-slate-800 rounded-xl shadow-sm border border-slate-200 dark:border-slate-700 p-5">
			<div class="flex items-center gap-3 mb-2">
				<i class="fas fa-lock text-sky-600 dark:text-sky-400"></i>
				<h2 class="text-lg font-bold text-slate-800 dark:text-slate-200">Account Security</h2>
			</div>
			<p class="text-sm text-green-600 mb-4 font-medium"><i class="fas fa-check-circle mr-1"></i> You now have a local password set and can change it here.</p>
			<button hx-get={templ.URL("/users/change-password")} hx-target="#modal-area" class="btn btn-danger w-full sm:w-auto shadow-sm">
				<i class="fas fa-key mr-2"></i> Change Password
			</button>
		</section>`),
	)
}

func (h *SettingsHandler) ShowChangeEmailModal(w http.ResponseWriter, r *http.Request) {
	htmlutil.RenderComponent(w, r, nil, settings.ChangeEmailModal(nil))
}

func (h *SettingsHandler) PostChangeEmail(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusBadRequest)
		return
	}

	if userCtx.Role == string(database.IdentityUserRoleAdmin) {
		htmlutil.RenderHTMXError(w, r, "Warning: Can not change admin email address", http.StatusUnprocessableEntity)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "SECURITY ALERT: Attempt to change admin email address",
			Details: map[string]string{
				"user_id":    userCtx.UserID.String(),
				"user_role":  userCtx.Role,
				"user_agent": r.UserAgent(),
			},
		})

		return
	}

	f.Required("new_email")
	f.IsEmail("new_email")
	newEmail := f.Get("new_email")

	user, err := h.service.Get(r.Context(), userCtx.UserID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusInternalServerError)

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get user details",
			Details: map[string]string{"error": err.Error()},
		})

		return
	}

	if newEmail == user.Email {
		f.Validator.AddError("new_email", "This is already your current email address.")
	}

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, settings.ChangeEmailModal(f))
		return
	}

	err = h.service.RequestEmailChange(r.Context(), user.UserID, newEmail, user.FirstName)
	if err != nil {
		f.Validator.AddError("generic", err.Error())
		htmlutil.RenderComponent(w, r, nil, settings.ChangeEmailModal(f))
		return
	}

	htmlutil.RenderSuccessAndClearTarget(w, r, "A verification link has been sent to your new email address.")
}

// VerifyEmailChangeHandler processes the link clicked by the user to change their email
func (h *SettingsHandler) VerifyEmailChangeHandler(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		htmlutil.HtmxRedirect(w, r, "/login")
		return
	}

	success, msg, err := h.service.ConfirmEmailChange(r.Context(), token)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "Email change verification failed",
			Details: map[string]string{"error": err.Error()},
		})
	}

	htmlutil.RenderPages(w, r, layouts.Auth("Email Change", "", ""), settings.EmailChangeResult(
		func() string {
			if success {
				return "Email Updated!"
			}
			return "Update Failed"
		}(),
		msg,
		success,
	))
}

func (h *SettingsHandler) ShowDeleteAccount(w http.ResponseWriter, r *http.Request) {
	htmlutil.RenderComponent(w, r, nil, settings.DeleteAccountModal(nil))
}

func (h *SettingsHandler) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	userCtx, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, err.Error())
		return
	}

	password := f.PasswordField("password")
	f.Required("password")

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, settings.DeleteAccountModal(f))
		return
	}

	err = h.service.DeleteAccount(r, userCtx.UserID, password)
	if err != nil {
		msg := errutil.ErrGenericError.Error()
		if !errors.Is(err, errutil.ErrUnexpectedError) {
			msg = err.Error()
		}

		htmlutil.RenderHTMXError(w, r, fmt.Sprintf("Failed to delete account: %s", msg), http.StatusInternalServerError)

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed user self-deletion",
			Details: map[string]string{"error": err.Error(), "user_id": userCtx.UserID.String()},
		})
		return
	}

	w.Header().Set("HX-Redirect", "/")
	w.WriteHeader(http.StatusOK)
}
