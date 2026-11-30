package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"qlikrasen/frontend/pages/admin"
	"qlikrasen/frontend/pages/admin/permissions"
	"qlikrasen/frontend/pages/admin/subjects"
	"qlikrasen/frontend/pages/admin/users"
	"qlikrasen/frontend/pages/logs"
	"qlikrasen/frontend/pages/queue"
	"qlikrasen/frontend/pkg/cards"
	"qlikrasen/frontend/pkg/hubshell"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/a-h/templ"
	"github.com/google/uuid"
)

// AdminHandler encapsulates handler functions
type AdminHandler struct {
	service *AdminService
}

// NewAdminHandler function initialise admin state and returns a pointer to AdminHandler Struct
func NewAdminHandler(service *AdminService) *AdminHandler {
	return &AdminHandler{
		service: service,
	}
}

func (h *AdminHandler) AdminDashboard(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	userTz := user.Timezone
	if userTz == "" {
		userTz = "Africa/Blantyre"
	}

	stats, err := h.service.GetDashboardStats(r.Context(), userTz)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load admin dashboard data",
			Details: map[string]string{"error": err.Error()},
		})

		stats = admin.AdminDashStats{}
	}

	htmlutil.RenderComponent(
		w,
		r,
		h.service.sessionManager,
		admin.AdminDashboard(stats),
	)
}

func (h *AdminHandler) ShowQueueTasks(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrNotPermitted.Error(), http.StatusForbidden)
		return
	}

	pageStr := r.URL.Query().Get("page")
	statusFilter := r.URL.Query().Get("status")

	tasks, pagination, err := h.service.GetQueueTasks(r.Context(), pageStr, statusFilter)
	if err != nil {
		errutil.BadServerErrResponse(w, "failed to fetch queue tasks")
		return
	}

	component := queue.TaskList(
		tasks,
		statusFilter,
		user.Timezone,
		user.Role,
		pagination.Page,
		pagination.TotalPages,
	)

	htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
}

func (h *AdminHandler) ConfirmRetryQueueTask(w http.ResponseWriter, r *http.Request) {
	taskIDStr := r.PathValue("id")

	taskID, err := uuid.Parse(taskIDStr)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid task ID", http.StatusBadRequest)
		return
	}

	component := queue.RetryTaskConfirmation(taskID)
	htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
}

func (h *AdminHandler) RetryQueueTask(w http.ResponseWriter, r *http.Request) {
	taskIDStr := r.PathValue("id")

	taskID, err := uuid.Parse(taskIDStr)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to retry task", http.StatusBadRequest)
		return
	}

	if err := h.service.RetryQueueTask(r.Context(), taskID); err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to retry task",
			Details: map[string]string{
				"error":   err.Error(),
				"task_id": taskID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to retry task", http.StatusInternalServerError)
		return
	}

	htmlutil.HtmxRedirect(w, r, r.Referer())
}

func (h *AdminHandler) ShowQueueCrons(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrNotPermitted.Error(), http.StatusForbidden)
		return
	}

	pageStr := r.URL.Query().Get("page")

	crons, pagination, err := h.service.GetQueueCrons(r.Context(), pageStr)
	if err != nil {
		errutil.BadServerErrResponse(w, "failed to fetch cron schedules")
		return
	}

	component := queue.CronList(
		crons,
		user.Role,
		user.Timezone,
		pagination.Page,
		pagination.TotalPages,
	)

	htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
}

func (h *AdminHandler) ShowSystemLogs(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusForbidden)
		return
	}

	cursorStr := r.URL.Query().Get("cursor")

	result, err := h.service.GetSystemLogs(r.Context(), cursorStr)
	if err != nil {
		errutil.BadServerErrResponse(w, "failed to fetch logs")
		return
	}

	if r.Header.Get("HX-Request") == "true" && cursorStr != "" {
		component := logs.LogRows(result.Logs, user.Timezone, result.NextCursor)
		htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
		return
	}

	component := logs.LogList(result.Logs, result.TotalLogs, user.Timezone, result.NextCursor)
	htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
}

func (h *AdminHandler) SystemHub(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/subjects", http.StatusSeeOther)
}

// ManageUsers lists users based on role and search params
func (h *AdminHandler) ManageUsers(w http.ResponseWriter, r *http.Request) {
	cursor := r.URL.Query().Get("cursor")
	search := r.URL.Query().Get("search")
	role := r.URL.Query().Get("role")

	data, err := h.service.ListUsers(r.Context(), cursor, search, role)
	if err != nil {
		errutil.BadServerErrResponse(w, "Failed to load users")
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load users",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		return
	}

	if r.Header.Get("HX-Request") == "true" && cursor != "" {
		component := users.UserRows(data.Users, data.NextCursor, data.SearchTerm, data.Role)
		htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
		return
	}

	component := users.UserList(data.Users, data.SearchTerm, data.Role, data.TotalUsers, data.NextCursor)

	htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
}

func (h *AdminHandler) CreateSupportForm(w http.ResponseWriter, r *http.Request) {
	htmlutil.RenderComponent(w, r, nil, users.CreateSupportModal(nil))
}

// CreateSupport handles the creation of support user
func (h *AdminHandler) CreateSupport(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid data")
		return
	}

	f.Required("first_name", "last_name", "gender", "email", "password")
	f.MinLength("first_name", 2)
	f.MaxLength("first_name", 20)
	f.MinLength("last_name", 2)
	f.MaxLength("last_name", 20)
	f.IsValidGender("gender")
	f.IsEmail("email")

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, users.CreateSupportModal(f))
		return
	}

	newSupport, err := h.service.CreateSupportStaff(
		r,
		f.Get("first_name"),
		f.Get("last_name"),
		f.Get("gender"),
		f.Get("email"),
		f.PasswordField("password"),
	)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to create support user",
			Details: map[string]string{"error": err.Error()},
		})
		f.Validator.AddError("generic", "Failed to create support staff. Email might be in use.")
		htmlutil.RenderComponent(w, r, nil, users.CreateSupportModal(f))
		return
	}

	listRow := database.ListUsersRow{
		UserID:    newSupport.UserID,
		FirstName: newSupport.FirstName,
		LastName:  newSupport.LastName,
		Email:     newSupport.Email.String,
		Status:    newSupport.Status,
		Role:      newSupport.Role,
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Support staff created successfully",
		users.UserRow(listRow, "afterbegin:#users-tbody"),
	)
}

// EditUserForm renders and edit form modal
func (h *AdminHandler) EditUserForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	user, err := h.service.GetUserByID(r.Context(), id)
	if err != nil {
		errutil.BadServerErrResponse(w, "User not found")
		return
	}

	htmlutil.RenderComponent(w, r, nil, users.EditUserModal(user, nil))
}

// UpdateUser processes the edit form
func (h *AdminHandler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	user, err := h.service.GetUserByID(r.Context(), id)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "User not found", http.StatusNotFound)
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid form data")
		return
	}

	f.Required("first_name", "last_name", "gender")
	f.MinLength("first_name", 2)
	f.MaxLength("last_name", 30)
	f.MinLength("last_name", 2)
	f.MaxLength("last_name", 30)
	f.IsEmail("email")
	f.IsPhone("phone")
	f.IsValidGender("gender")

	email := f.Get("email")
	phone := f.Get("phone")
	if phone == "" && email == "" {
		f.Validator.AddError("generic", "Email or phone must be provided")
	}

	version := f.Get("version")
	parsedVersion, err := stringutil.ConvertStringToInt(version)
	if err != nil {
		f.Validator.AddError("generic", "Missing or invalid version number")
	}

	firstName := stringutil.SanitizePlain(f.Get("first_name"))
	lastName := stringutil.SanitizePlain(f.Get("last_name"))
	gender := stringutil.SanitizePlain(f.Get("gender"))
	password := f.Get("password")

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, users.EditUserModal(user, f))
		return
	}

	updatedUser, err := h.service.UpdateUser(r.Context(), r, id, firstName, lastName, gender, email, phone, password, int32(parsedVersion), &user)
	if err != nil {
		if err.Error() == "user was modified by another process" {
			htmlutil.RenderHTMXConflict(w, r)
			return
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to update user information",
			Details: map[string]string{"userID": id.String(), "error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to update user", http.StatusInternalServerError)
		return
	}

	listRow := database.ListUsersRow{
		UserID:    updatedUser.UserID,
		FirstName: updatedUser.FirstName,
		LastName:  updatedUser.LastName,
		Email:     updatedUser.Email.String,
		Status:    updatedUser.Status,
		Role:      updatedUser.Role,
	}

	htmlutil.RenderSuccessAndClearTarget(w, r, "User updated successfully",
		users.UserRow(listRow, "true"))
}

// ToggleBlockUser handles both block and unblock
func (h *AdminHandler) ToggleBlockUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	action := r.PathValue("action")
	shouldBlock := action == "block"

	updatedUser, err := h.service.ToggleBlockUser(r.Context(), r, id, shouldBlock)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to block/unblock user",
			Details: map[string]string{"userID": id.String(), "error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to update user status", http.StatusInternalServerError)
		return
	}

	listRow := database.ListUsersRow{
		UserID:    updatedUser.UserID,
		FirstName: updatedUser.FirstName,
		LastName:  updatedUser.LastName,
		Email:     updatedUser.Email.String,
		Status:    updatedUser.Status,
		Role:      updatedUser.Role,
	}

	msg := "User unblocked successfully"
	if shouldBlock {
		msg = "User blocked successfully"
	}

	htmlutil.RenderSuccessAndClearTarget(w, r, msg,
		users.UserRow(listRow, "true"))
}

func (h *AdminHandler) DeleteUserForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	user, err := h.service.GetUserByID(r.Context(), id)
	if err != nil {
		errutil.BadServerErrResponse(w, "User not found")
		return
	}

	htmlutil.RenderComponent(w, r, nil, users.DeleteConfirmationModal(user.UserID.String()))
}

// DeleteUser handles the deletion
func (h *AdminHandler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	err = h.service.DeleteUser(r.Context(), r, id)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to delete user",
			Details: map[string]string{"userID": id.String(), "error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to delete user", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "User deleted successfully",
		templ.Raw(fmt.Sprintf(`<tr id="user-row-%s" hx-swap-oob="delete"></tr>`, id.String())),
	)
}

func (h *AdminHandler) ManageSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrUnauthorizedClaim.Error(), http.StatusUnauthorized)
		return
	}

	settings, err := h.service.GetSystemSettings(r.Context())
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get system settings",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	config := hubshell.HubConfig{
		BaseURL:     "/admin",
		Key:         "settings",
		Title:       "Settings",
		Description: "Configure platform-wide parameters and service fees.",
		Content:     admin.SettingsForm(user.Timezone, settings),
		Guide: cards.PageGuide(
			"Platform Settings",
			"Global configurations that affect all transactions and users.",
			[]string{
				"Platform fee is a percentage of tutor earnings.",
				"Changes are versioned to prevent conflicts.",
			},
			"guide-settings",
		),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, admin.SystemHubTabs()))
}

// ConfirmSettingsUpdate validates form input and opens the security & impact confirmation modal
func (h *AdminHandler) ConfirmSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid request data")
		return
	}

	f.Required(
		"platform_fee", "escrow_days", "billing_cycle", "dispute_window",
		"min_group_class_price", "assignment_base_price",
		"max_video_conference_capacity", "max_group_class_capacity", "max_tutor_subjects",
		"max_active_gigs", "version", "currency", "exchange_rate_usd_mwk",
	)

	if !f.Valid() || f.GetInt("version") == 0 {
		htmlutil.RenderHTMXError(w, r, "Validation failed. Please check your inputs.", http.StatusUnprocessableEntity)
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, admin.SettingsConfirmationModal(f))
}

// UpdateSettings processes the system settings update form
func (h *AdminHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	adminUser, ok := securityutils.GetUserFromContext(r.Context())
	if !ok && adminUser.Role != string(database.IdentityUserRoleAdmin) {
		htmlutil.RenderHTMXError(w, r, errutil.ErrNotPermitted.Error(), http.StatusForbidden)
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid request data")
		return
	}

	f.Required(
		"platform_fee", "escrow_days", "billing_cycle", "dispute_window",
		"min_group_class_price", "assignment_base_price",
		"max_video_conference_capacity", "max_group_class_capacity", "max_tutor_subjects",
		"max_active_gigs", "version", "currency", "exchange_rate_usd_mwk",
	)
	f.ExactLength("currency", 3)

	if f.GetNumber[int]("max_video_conference_capacity") < f.GetNumber[int]("max_group_class_capacity") {
		f.Validator.AddError("generic", "More students allowed than the live meeting can handle")
	}

	if !f.Valid() || f.GetInt("version") == 0 {
		htmlutil.RenderHTMXError(w, r, "Validation failed. Please check your inputs.\nHINT: The maximum allowable people in a video call should be higher than the maximum class capacity", http.StatusUnprocessableEntity)
		return
	}

	updatedSettings, err := h.service.UpdateSettings(
		adminUser.UserID,
		r,
		f.Get("platform_fee"),
		f.Get("min_group_class_price"),
		f.Get("assignment_base_price"),
		int32(f.GetInt("escrow_days")),
		f.Get("billing_cycle"),
		f.Get("dispute_window"),
		int32(f.GetInt("max_video_conference_capacity")),
		int32(f.GetInt("max_group_class_capacity")),
		int32(f.GetInt("max_tutor_subjects")),
		int32(f.GetInt("max_active_gigs")),
		f.Get("currency"),
		f.Get("exchange_rate_usd_mwk"),
		f.Get("social_login_enabled") == "true",
		int32(f.GetInt("version")),
	)
	if err != nil {
		if errors.Is(err, errutil.ErrEditConflict) {
			htmlutil.RenderHTMXConflict(w, r)
			return
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to update system settings",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to update settings.", http.StatusInternalServerError)
		return
	}

	if err := h.service.sysCache.Refresh(r.Context()); err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to refresh system cache after update",
			Details: map[string]string{"error": err.Error()},
		})
	}

	htmlutil.RenderSuccessWithContent(
		w, r,
		admin.SettingsForm(adminUser.Timezone, database.GetSystemSettingsRow{
			PlatformFee:                updatedSettings.PlatformFee,
			EscrowDays:                 updatedSettings.EscrowDays,
			BillingCycle:               updatedSettings.BillingCycleInterval,
			DisputeWindow:              updatedSettings.DisputeWindowInterval,
			MinGroupClassPrice:         updatedSettings.MinGroupClassPrice,
			AssignmentBasePrice:        updatedSettings.AssignmentBasePrice,
			MaxVideoConferenceCapacity: updatedSettings.MaxVideoConferenceCapacity,
			MaxGroupClassCapacity:      updatedSettings.MaxGroupClassCapacity,
			MaxTutorSubjects:           updatedSettings.MaxTutorSubjects,
			MaxActiveGigs:              updatedSettings.MaxActiveGigs,
			Currency:                   updatedSettings.Currency,
			ExchangeRateUsdMwk:         updatedSettings.ExchangeRateUsdMwk,
			Version:                    updatedSettings.Version,
			SocialLoginEnabled:         updatedSettings.SocialLoginEnabled,
			UpdatedAt:                  updatedSettings.UpdatedAt,
		}),
		"Platform settings updated successfully.",
	)
}

func (h *AdminHandler) ManageSubjects(w http.ResponseWriter, r *http.Request) {
	page := r.URL.Query().Get("page")
	search := r.URL.Query().Get("search")
	category := r.URL.Query().Get("category")

	data, err := h.service.ListSubjects(r.Context(), page, category, search)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to list subjects",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	config := hubshell.HubConfig{
		BaseURL:          "/admin",
		Key:              "subjects",
		Title:            "Subjects",
		Description:      "Manage platform settings and taxonomy.",
		ActionLabel:      "New",
		ActionURL:        "/admin/subjects/create",
		ActionTrigger:    "#modal-area",
		SecondaryActions: subjects.SubjectSearch(data.SearchTerm, category),
		Content:          subjects.SubjectTable(data.Subjects, data.SearchTerm, category, data.Pagination.Page, data.Pagination.TotalPages, data.Total),
		Guide: cards.PageGuide(
			"Subject Taxonomy",
			"Subjects categorize all learning materials and tutor gigs on the platform.",
			[]string{
				"Create subjects with unique slugs.",
				"Assign categories to group similar subjects.",
			},
			"guide-subjects",
		),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, admin.SystemHubTabs()))
}

// CreateSubjectForm renders the empty modal
func (h *AdminHandler) CreateSubjectForm(w http.ResponseWriter, r *http.Request) {
	htmlutil.RenderComponent(w, r, nil, subjects.SubjectModal(nil, nil))
}

// CreateSubject processes the POST request
func (h *AdminHandler) CreateSubject(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid data")
		return
	}

	f.Required("name", "category")
	f.MaxLength("name", 100)
	f.MaxLength("slug", 50)

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, subjects.SubjectModal(nil, f))
		return
	}

	newSub, err := h.service.CreateSubject(
		r,
		f.Get("name"),
		f.Get("slug"),
		f.Get("description"),
		f.Get("category"),
	)
	if err != nil {
		if strings.Contains(err.Error(), "unique constraint") {
			f.Validator.AddError("slug", "This slug or name already exists.")
			htmlutil.RenderComponent(w, r, nil, subjects.SubjectModal(nil, f))
			return
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to create subject",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to create subject", http.StatusInternalServerError)
		return
	}

	listRow := database.ListSubjectsRow{
		SubjectID:    newSub.SubjectID,
		Name:         newSub.Name,
		Slug:         newSub.Slug,
		Category:     newSub.Category,
		VariantCount: 0,
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Subject created successfully",
		subjects.SubjectRow(listRow, "afterbegin:#subjects-tbody"),
	)
}

// EditSubjectForm renders the modal with existing data
func (h *AdminHandler) EditSubjectForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid ID")
		return
	}

	subject, err := h.service.GetSubjectByID(r.Context(), id)
	if err != nil {
		errutil.BadServerErrResponse(w, "Subject not found")
		return
	}

	htmlutil.RenderComponent(w, r, nil, subjects.SubjectModal(&subject, nil))
}

// UpdateSubject processes the PUT request
func (h *AdminHandler) UpdateSubject(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid ID")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid data")
		return
	}

	f.Required("name", "category", "version")
	version := f.GetInt("version")

	if !f.Valid() {
		sub, _ := h.service.GetSubjectByID(r.Context(), id)
		htmlutil.RenderComponent(w, r, nil, subjects.SubjectModal(&sub, f))
		return
	}

	updatedSub, err := h.service.UpdateSubject(r, id, f.Get("name"), f.Get("slug"), f.Get("description"), f.Get("category"), int32(version))
	if err != nil {
		if strings.Contains(err.Error(), "unique constraint") {
			f.Validator.AddError("slug", "This slug or name already exists.")
			sub, _ := h.service.GetSubjectByID(r.Context(), id)
			htmlutil.RenderComponent(w, r, nil, subjects.SubjectModal(&sub, f))
			return
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to update subject",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to update subject", http.StatusInternalServerError)
		return
	}

	variantCount, _ := h.service.CountVariantsForSubject(r.Context(), updatedSub.SubjectID)

	listRow := database.ListSubjectsRow{
		SubjectID:    updatedSub.SubjectID,
		Name:         updatedSub.Name,
		Slug:         updatedSub.Slug,
		Category:     updatedSub.Category,
		VariantCount: variantCount,
	}

	htmlutil.RenderSuccessAndClearTarget(w, r, "Subject updated successfully",
		subjects.SubjectRow(listRow, "true"))
}

// ConfirmDeleteSubject renders the delete confirmation modal
func (h *AdminHandler) ConfirmDeleteSubject(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Subject ID")
		return
	}

	subject, err := h.service.GetSubjectByID(r.Context(), id)
	if err != nil {
		errutil.BadServerErrResponse(w, "Subject not found")
		return
	}

	htmlutil.RenderComponent(w, r, nil, subjects.DeleteSubjectModal(id.String(), subject.Name))
}

// DeleteSubject processes the DELETE request
func (h *AdminHandler) DeleteSubject(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid subject selected", http.StatusBadRequest)
		return
	}

	err = h.service.DeleteSubject(r, id)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to delete subject",
			Details: map[string]string{"error": err.Error()},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to delete subject.", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Subject deleted successfully",
		templ.Raw(fmt.Sprintf(`<tr id="subject-row-%s" hx-swap-oob="delete"></tr>`, id.String())),
	)
}

// ManageSubjectVariants renders the list of variants for a subject
func (h *AdminHandler) ManageSubjectVariants(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid subject selection")
		return
	}

	sub, err := h.service.GetSubjectByID(r.Context(), id)
	if err != nil {
		errutil.BadServerErrResponse(w, "Subject not found")
		return
	}

	variants, err := h.service.queries.GetVariantsForSubject(r.Context(), sub.SubjectID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get subject's variants",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	curricula, _ := h.service.queries.ListCurricula(r.Context())

	htmlutil.RenderComponent(w, r, h.service.sessionManager, subjects.VariantManager(sub, variants, curricula))
}

// CreateVariantModal renders the empty modal
func (h *AdminHandler) CreateVariantModal(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid subject ID")
		return
	}

	curricula, _ := h.service.queries.ListCurricula(r.Context())
	htmlutil.RenderComponent(w, r, h.service.sessionManager, subjects.VariantModal(id, nil, curricula, nil))
}

// CreateVariant handles the POST submission
func (h *AdminHandler) CreateVariant(w http.ResponseWriter, r *http.Request) {
	subID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "invalid subject ID")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "invalid input")
		return
	}

	f.Required("level")
	if !f.Valid() {
		curricula, _ := h.service.queries.ListCurricula(r.Context())
		htmlutil.RenderComponent(w, r, nil, subjects.VariantModal(subID, nil, curricula, f))
		return
	}

	level := f.Get("level")
	currNameIDStr := f.Get("curriculum")

	var curriculumID uuid.NullUUID
	var currName string

	if currNameIDStr != "" {
		parts := strings.Split(currNameIDStr, "|")
		if len(parts) == 2 {
			currName = parts[0]
			uid, err := uuid.Parse(parts[1])
			if err == nil {
				curriculumID = uuid.NullUUID{UUID: uid, Valid: true}
			}
		}
	}

	newVar, err := h.service.queries.CreateVariant(r.Context(), database.CreateVariantParams{
		SubjectID:    subID,
		Level:        database.IdentityEducationLevel(level),
		CurriculumID: curriculumID,
		IsActive:     true,
	})
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to create subject variant",
			Details: map[string]string{"error": err.Error()},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to create variant", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Variant created successfully",
		subjects.VariantRow(subID, newVar.VariantID, string(newVar.Level), currName, newVar.IsActive, "afterbegin:#variants-tbody"),
	)
}

// EditVariantModal renders the modal pre-filled with existing data
func (h *AdminHandler) EditVariantModal(w http.ResponseWriter, r *http.Request) {
	subID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid subject")
		return
	}

	varID, err := uuid.Parse(r.PathValue("variantID"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid variant")
		return
	}

	variant, err := h.service.queries.GetVariantByID(r.Context(), varID)
	if err != nil {
		errutil.BadServerErrResponse(w, "Variant not found")
		return
	}

	curricula, _ := h.service.queries.ListCurricula(r.Context())
	htmlutil.RenderComponent(w, r, h.service.sessionManager, subjects.VariantModal(subID, &variant, curricula, nil))
}

// UpdateVariant handles the PUT submission
func (h *AdminHandler) UpdateVariant(w http.ResponseWriter, r *http.Request) {
	subID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid subject selection")
		return
	}

	varID, err := uuid.Parse(r.PathValue("variantID"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid variant selection")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid input ")
		return
	}

	f.Required("level")

	if !f.Valid() {
		variant, _ := h.service.queries.GetVariantByID(r.Context(), varID)
		curricula, _ := h.service.queries.ListCurricula(r.Context())
		htmlutil.RenderComponent(w, r, nil, subjects.VariantModal(subID, &variant, curricula, f))
		return
	}

	level := f.Get("level")
	currNameIDStr := f.Get("curriculum")
	isActive := f.Get("is_active") == "true"
	version := f.GetInt("version")

	var curriculumID uuid.NullUUID
	var currName string

	if currNameIDStr != "" {
		parts := strings.Split(currNameIDStr, "|")
		if len(parts) == 2 {
			currName = parts[0]
			uid, err := uuid.Parse(parts[1])
			if err == nil {
				curriculumID = uuid.NullUUID{UUID: uid, Valid: true}
			}
		}
	}

	newVar, err := h.service.queries.UpdateVariant(r.Context(), database.UpdateVariantParams{
		Level:        database.IdentityEducationLevel(level),
		CurriculumID: curriculumID,
		IsActive:     isActive,
		VariantID:    varID,
		Version:      int32(version),
	})
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to update subject variant",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to update variant", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Variant updated successfully",
		subjects.VariantRow(newVar.SubjectID, newVar.VariantID, string(newVar.Level), currName, newVar.IsActive, "true"),
	)
}

func (h *AdminHandler) ConfirmDeleteVariant(w http.ResponseWriter, r *http.Request) {
	subjectID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Subject ID")
		return
	}

	variantID, err := uuid.Parse(r.PathValue("variantID"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Subject Variant")
		return
	}

	variant, err := h.service.GetVariantByID(r.Context(), variantID)
	if err != nil {
		errutil.BadServerErrResponse(w, "Subject not found")
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, subjects.DeleteVariantModal(subjectID, variantID, variant.SubjectName))
}

// DeleteVariant handles the DELETE request
func (h *AdminHandler) DeleteVariant(w http.ResponseWriter, r *http.Request) {
	varID, err := uuid.Parse(r.PathValue("variantID"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid variant selected", http.StatusBadRequest)
		return
	}

	err = h.service.queries.DeleteVariant(r.Context(), varID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to delete variant",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to delete variant.", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Variant deleted successfully",
		templ.Raw(fmt.Sprintf(`<tr id="variant-row-%s" hx-swap-oob="delete"></tr>`, varID)),
	)
}

// ManagePermissions renders the permissions hub tab
func (h *AdminHandler) ManagePermissions(w http.ResponseWriter, r *http.Request) {
	search := r.URL.Query().Get("search")
	cursor := r.URL.Query().Get("cursor")

	data, err := h.service.ListStaffProfiles(r.Context(), cursor, search)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to list staff profiles",
			Details: map[string]string{"error": err.Error()},
		})
	}

	if r.Header.Get("HX-Request") == "true" && cursor != "" {
		component := permissions.StaffRows(data.Staff, data.NextCursor, data.SearchTerm)
		htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
		return
	}

	config := hubshell.HubConfig{
		BaseURL:          "/admin",
		Key:              "permissions",
		Title:            "Staff Permissions",
		Description:      "Manage access rights and departmental roles for support and admin staff.",
		SecondaryActions: permissions.StaffSearch(search),
		Content:          permissions.StaffTable(data.Staff, data.NextCursor, data.SearchTerm, data.Total),
		Guide: cards.PageGuide(
			"Staff Access Control",
			"Control what actions your support team can perform on the platform.",
			[]string{
				"Toggle specific operational capabilities like refunds or dispute handling.",
				"Assign staff to distinct departments for better organization.",
			},
			"guide-permissions",
		),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, admin.SystemHubTabs()))
}

// EditPermissionsForm renders the modal to edit a staff member's permissions
func (h *AdminHandler) EditPermissionsForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid staff user", http.StatusBadRequest)
		return
	}

	profile, err := h.service.GetStaffProfileWithUser(r.Context(), id)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Staff profile not found", http.StatusInternalServerError)

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get user profile",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": id.String(),
			},
		})
		return
	}

	htmlutil.RenderComponent(w, r, nil, permissions.EditPermissionsModal(profile, nil))
}

// UpdatePermissions handles the form submission for staff permissions
func (h *AdminHandler) UpdatePermissions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid form data")
		return
	}

	canVerify := f.Get("can_verify_tutors") == "on"
	canSettle := f.Get("can_settle_disputes") == "on"
	canRefund := f.Get("can_refund_payments") == "on"
	department := f.Get("department")

	updatedProfile, err := h.service.UpdateStaffPermissions(r, id, department, canVerify, canSettle, canRefund)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to update permissions",
			Details: map[string]string{"userID": id.String(), "error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to update permissions", http.StatusInternalServerError)
		return
	}

	rowDetails, err := h.service.GetStaffProfileWithUser(r.Context(), id)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get user profile",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": id.String(),
			},
		})
	}

	listRow := database.ListStaffProfilesRow{
		UserID:            updatedProfile.UserID,
		FirstName:         rowDetails.FirstName,
		LastName:          rowDetails.LastName,
		Role:              rowDetails.Role,
		Department:        updatedProfile.Department,
		CanVerifyTutors:   updatedProfile.CanVerifyTutors,
		CanSettleDisputes: updatedProfile.CanSettleDisputes,
		CanRefundPayments: updatedProfile.CanRefundPayments,
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Permissions updated successfully",
		permissions.StaffRow(listRow, "true"),
	)
}
