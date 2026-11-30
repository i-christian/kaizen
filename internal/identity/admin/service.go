/*
Package admin provides the core business logic and HTTP handlers for platform administration.

It manages the "System Hub," a centralized administrative interface for:
  - System Settings: Versioned control of platform-wide parameters like service fees.
  - Subject Taxonomy: Management of the global categorization system for tutoring gigs.
  - User Management: Administrative control over staff, tutors, and students (blocking, editing, and roles).
  - Audit Logs: System-wide activity tracking for security and accountability.

The package follows a service-handler pattern, utilizing HTMX for reactive UI updates
and Templ for type-safe component rendering.
*/
package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"qlikrasen/frontend/pages/admin"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/db"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/monitor"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"
	"qlikrasen/internal/pkg/vcs"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"github.com/i-christian/pgqueue"
)

const (
	queueItemsPerPage = 20
	logsPerPage       = 20
	totalUsersPerPage = 20
	totalStaffPerPage = 15
	subjectsPerPage   = 15
)

type UserListResult struct {
	Users      []database.ListUsersRow
	TotalUsers int64
	SearchTerm string
	Role       string
	NextCursor string
}

type SystemLogsResult struct {
	Logs       []database.GetFullSystemLogsRow
	NextCursor string
	TotalLogs  int64
}

type SubjectListResult struct {
	Subjects   []database.ListSubjectsRow
	Pagination htmlutil.Pagination
	Total      int64
	SearchTerm string
}

// AdminService encapsulates admin related state and functions
type AdminService struct {
	distributor     worker.Distributor
	queries         *database.Queries
	taskDistributor *worker.TaskDistributor
	appMonitor      *monitor.AppMonitor
	logger          *slog.Logger
	conn            *sql.DB
	sysCache        *sysconfig.Cache
	sessionManager  *scs.SessionManager
}

// NewAdminService function initialise admin state and returns a pointer to AdminService Struct
func NewAdminService(
	conn *sql.DB,
	q *database.Queries,
	l *slog.Logger,
	scm *scs.SessionManager,
	sysCache *sysconfig.Cache,
	taskDist *worker.TaskDistributor,
	appMonitor *monitor.AppMonitor,
) *AdminService {
	return &AdminService{
		distributor:     taskDist,
		taskDistributor: taskDist,
		appMonitor:      appMonitor,
		queries:         q,
		sysCache:        sysCache,
		logger:          l,
		sessionManager:  scm,
		conn:            conn,
	}
}

// GetDashboardStats fetches the aggregated stats for the admin dashboard
func (a *AdminService) GetDashboardStats(ctx context.Context, timezone string) (admin.AdminDashStats, error) {
	row, err := a.queries.GetAdminDashboardStats(ctx)
	if err != nil {
		return admin.AdminDashStats{}, err
	}

	metrics := a.appMonitor.Snapshot()
	health := a.appMonitor.CheckReadiness(ctx)

	var degraded []string
	for name, state := range health.Services {
		if state != string(monitor.StatusUp) {
			degraded = append(degraded, fmt.Sprintf("%s: %s", name, state))
		}
	}

	dbHealth := db.Health(a.conn)
	waitCount, _ := stringutil.ConvertStringToInt64(dbHealth["wait_count"])
	openConns, _ := stringutil.ConvertStringToInt(dbHealth["open_connections"])

	queueStats, _ := a.taskDistributor.Client.Stats(ctx)

	rawCrons, _ := a.taskDistributor.Client.ListCronJobs(ctx, pgqueue.Pagination{Limit: 10})
	var cronViews []admin.CronJobView
	for _, c := range rawCrons {
		var prevRun, nextRun time.Time
		if c.LastRunAt.Valid {
			prevRun = c.LastRunAt.Time
		}
		if c.NextRunAt.Valid {
			nextRun = c.NextRunAt.Time
		}

		cronViews = append(cronViews, admin.CronJobView{
			ID:      c.ID.String(),
			NextRun: nextRun,
			PrevRun: prevRun,
		})
	}

	return admin.AdminDashStats{
		TotalStudents:  row.TotalStudents,
		NewStudents:    row.NewStudents,
		TotalUsers:     row.TotalUsers,
		TotalStaff:     row.TotalStaff,
		CollectionRate: row.CollectionRate,
		TotalIncidents: row.TotalIncidents,

		WeeklyRevenue:  row.WeeklyRevenue,
		MonthlyRevenue: row.MonthlyRevenue,
		YearlyRevenue:  row.YearlyRevenue,
		TotalEscrow:    row.TotalEscrow,
		PendingPayouts: row.PendingPayouts,

		Timezone:       timezone,
		AppName:        fmt.Sprintf("%s Overview", stringutil.ProjectName()),
		AppVersion:     vcs.Version(),
		ConfigMismatch: !row.IsConfigured,

		SystemOffline:    health.Status == monitor.StatusDown,
		SystemStatus:     string(health.Status),
		TotalRequests:    metrics.TotalRequests,
		ErrorRate:        metrics.ErrorRate,
		AvgLatencyMs:     metrics.AvgLatencyMs,
		DegradedServices: degraded,

		DBStatus:      dbHealth["status"],
		DBWaitCount:   waitCount,
		DBOpenConns:   openConns,
		DBLoadMessage: dbHealth["message"],

		QueuePending:    queueStats.Pending,
		QueueProcessing: queueStats.Processing,
		QueueFailed:     queueStats.Failed,
		QueueDone:       queueStats.Done,
		ActiveCrons:     cronViews,
	}, nil
}

// GetQueueTasks fetches tasks with pagination and optional status filtering
func (a *AdminService) GetQueueTasks(ctx context.Context, pageStr string, statusFilter string) ([]pgqueue.TaskInfo, *htmlutil.Pagination, error) {
	var filter *pgqueue.Status
	if statusFilter != "" && statusFilter != "all" {
		s := pgqueue.Status(statusFilter)
		filter = &s
	}

	stats, _ := a.taskDistributor.Client.Stats(ctx)
	var totalItems int64

	switch statusFilter {
	case string(pgqueue.TaskPending):
		totalItems = int64(stats.Pending)
	case string(pgqueue.TaskProcessing):
		totalItems = int64(stats.Processing)
	case string(pgqueue.TaskFailed):
		totalItems = int64(stats.Failed)
	case string(pgqueue.TaskDone):
		totalItems = int64(stats.Done)
	default:
		totalItems = int64(stats.Pending + stats.Processing + stats.Failed + stats.Done)
	}

	pagination := htmlutil.NewPagination(pageStr, queueItemsPerPage, totalItems)

	tasks, err := a.taskDistributor.Client.ListTasks(ctx, filter, pgqueue.Pagination{
		Limit:  pagination.Limit,
		Offset: pagination.Offset,
	})
	if err != nil {
		return nil, nil, err
	}

	return tasks, &pagination, nil
}

func (a *AdminService) RetryQueueTask(ctx context.Context, taskID uuid.UUID) error {
	return a.taskDistributor.Client.RetryTask(ctx, taskID)
}

// GetQueueCrons fetches scheduled crons with pagination
func (a *AdminService) GetQueueCrons(ctx context.Context, pageStr string) ([]pgqueue.CronJob, *htmlutil.Pagination, error) {
	total, err := a.taskDistributor.Client.CountCronJobs(ctx)
	if err != nil {
		return nil, nil, err
	}

	pagination := htmlutil.NewPagination(pageStr, queueItemsPerPage, total)

	crons, err := a.taskDistributor.Client.ListCronJobs(ctx, pgqueue.Pagination{
		Limit:  pagination.Limit,
		Offset: pagination.Offset,
	})
	if err != nil {
		return nil, nil, err
	}

	return crons, &pagination, nil
}

func (a *AdminService) GetSystemLogs(ctx context.Context, cursorStr string) (*SystemLogsResult, error) {
	totalLogs, err := a.queries.CountAuditLogs(ctx)
	if err != nil {
		return nil, err
	}

	limit := logsPerPage
	params := database.GetFullSystemLogsParams{
		LimitParam: int32(limit),
	}

	if cursorTime, cursorID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		params.CursorCreatedAt = sql.NullTime{Time: cursorTime, Valid: true}

		var uid uuid.NullUUID
		uid.Scan(cursorID)
		params.CursorLogID = uid
	}

	logs, err := a.queries.GetFullSystemLogs(ctx, params)
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(logs) == int(limit) {
		lastLog := logs[len(logs)-1]
		nextCursor = htmlutil.EncodeCursor(lastLog.CreatedAt, lastLog.LogID.String())
	}

	return &SystemLogsResult{
		Logs:       logs,
		NextCursor: nextCursor,
		TotalLogs:  totalLogs,
	}, nil
}

func (a *AdminService) ListUsers(ctx context.Context, cursorStr, searchTerm, role string) (*UserListResult, error) {
	dbSearchTerm := strings.TrimSpace(searchTerm)
	limit := int32(totalUsersPerPage)

	params := database.ListUsersParams{
		SearchTerm: dbSearchTerm,
		Role: database.NullIdentityUserRole{
			IdentityUserRole: database.IdentityUserRole(role),
			Valid:            role != "",
		},
		LimitParam: limit,
	}

	if last, first, id, ok := decodeUserCursor(cursorStr); ok {
		params.CursorLastName = sql.NullString{String: last, Valid: true}
		params.CursorFirstName = sql.NullString{String: first, Valid: true}
		var uid uuid.NullUUID
		uid.Scan(id)

		params.CursorID = uid
	}

	users, err := a.queries.ListUsers(ctx, params)
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(users) == int(limit) {
		lastU := users[len(users)-1]
		nextCursor = encodeUserCursor(lastU.LastName, lastU.FirstName, lastU.UserID.String())
	}

	totalUsers, err := a.queries.CountUsers(ctx, database.CountUsersParams{
		SearchTerm: dbSearchTerm,
		Role: database.NullIdentityUserRole{
			IdentityUserRole: database.IdentityUserRole(role),
			Valid:            role != "",
		},
	})
	if err != nil {
		return nil, err
	}

	return &UserListResult{
		Users:      users,
		TotalUsers: totalUsers,
		SearchTerm: searchTerm,
		Role:       role,
		NextCursor: nextCursor,
	}, nil
}

// GetUserByID fetches a single user for editing
func (a *AdminService) GetUserByID(ctx context.Context, id uuid.UUID) (database.GetUserDetailsRow, error) {
	return a.queries.GetUserDetails(ctx, id)
}

// CreateSupportStaff handles the transaction for creating a staff user and their profile
func (a *AdminService) CreateSupportStaff(r *http.Request, firstName, lastName, gender, email, password string) (*database.IdentityUser, error) {
	ctx := r.Context()
	hashedPassword, err := securityutils.HashPassword(password)
	if err != nil {
		return nil, err
	}

	tx, err := a.conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	qtx := a.queries.WithTx(tx)

	user, err := qtx.CreateUser(ctx, database.CreateUserParams{
		FirstName:        stringutil.CapitaliseString(firstName),
		LastName:         stringutil.CapitaliseString(lastName),
		Email:            sql.NullString{String: email, Valid: true},
		Username:         securityutils.CreateUsername(string(database.IdentityUserRoleSupport)),
		Role:             database.IdentityUserRoleSupport,
		PasswordHash:     hashedPassword,
		HasLocalPassword: true,
		Gender:           database.IdentityGender(gender),
	})
	if err != nil {
		return nil, err
	}

	_, err = qtx.CreateStaffProfile(ctx, database.CreateStaffProfileParams{
		UserID:            user.UserID,
		Department:        sql.NullString{String: "General Support", Valid: true},
		CanVerifyTutors:   true,
		CanSettleDisputes: true,
		CanRefundPayments: true,
	})
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	audit.LogAction(a.distributor, database.MessagingAuditActionTypeAccountCreation,
		uuid.NullUUID{UUID: user.UserID, Valid: true},
		map[string]string{
			"type": "support_staff",
			"role": "support",
		}, r, a.logger)

	return &user, nil
}

// UpdateUser handles the transaction, password hashing, and audit logging
func (a *AdminService) UpdateUser(ctx context.Context, r *http.Request, userID uuid.UUID, firstName, lastName, gender, email, phone, password string, version int32, originalUser *database.GetUserDetailsRow) (*database.IdentityUser, error) {
	tx, err := a.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	qtx := a.queries.WithTx(tx)

	userUpdate := true

	updateInfo := database.EditUserByAdminParams{
		UserID:    userID,
		FirstName: firstName,
		LastName:  lastName,
		Gender:    database.IdentityGender(gender),
		Email:     sql.NullString{String: email, Valid: email != ""},
		Phone:     sql.NullString{String: phone, Valid: phone != ""},
		Version:   version,
	}

	user, err := qtx.EditUserByAdmin(ctx, updateInfo)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrEditConflict
		}
		return nil, err
	}

	passwordChanged := false
	if len(strings.TrimSpace(password)) > 0 {
		hashedPassword, err := securityutils.HashPassword(password)
		if err != nil {
			return nil, err
		}

		err = qtx.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{
			UserID:           userID,
			HasLocalPassword: true,
			PasswordHash:     string(hashedPassword),
		})
		if err != nil {
			return nil, err
		}

		_ = qtx.DeleteAllUserSessions(ctx, userID)
		passwordChanged = true
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	targetID := uuid.NullUUID{UUID: userID, Valid: true}

	if userUpdate {
		auditDetails := map[string]string{
			"old_email": originalUser.Email,
			"new_email": email,
			"old_name":  originalUser.FirstName + " " + originalUser.LastName,
			"new_name":  firstName + " " + lastName,
		}
		audit.LogAction(a.distributor, database.MessagingAuditActionTypeProfileUpdate, targetID, auditDetails, r, a.logger)
	}

	if passwordChanged {
		auditDetails := map[string]string{
			"user_role": string(originalUser.Role),
		}
		audit.LogAction(a.distributor, database.MessagingAuditActionTypePasswordChange, targetID, auditDetails, r, a.logger)
	}

	return &user, nil
}

func (a *AdminService) DeleteUser(ctx context.Context, r *http.Request, userID uuid.UUID) error {
	pendingCount, err := a.queries.CountUserPendingInvoices(ctx, userID)
	if err != nil {
		return errors.Join(errutil.ErrUnexpectedError, fmt.Errorf("failed to check invoice status: %w", err))
	}

	if pendingCount > 0 {
		return fmt.Errorf("cannot delete user: account has %d pending or overdue invoices", pendingCount)
	}

	userFiles, _ := a.queries.GetUserFileIDs(ctx, userID)
	if len(userFiles) > 0 {
		dErr := a.queries.SoftDeleteFiles(ctx, database.SoftDeleteFilesParams{
			UploaderID: userID,
			FileIds:    userFiles,
		})
		if dErr != nil {
			errutil.LogWarn(a.logger, errutil.LogDetails{
				Message: "failed to soft delete user files",
				Details: map[string]string{
					"user_id": userID.String(),
					"error":   dErr.Error(),
				},
			})
		}

	}

	err = a.queries.SoftDeleteAndAnonymizeUser(ctx, userID)
	if err != nil {
		return errors.Join(errutil.ErrUnexpectedError, err)
	}

	err = a.queries.DeleteAllUserSessions(ctx, userID)
	if err != nil {
		errutil.LogError(a.logger, errutil.LogDetails{
			Message: "failed to clean up user sessions",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	targetID := uuid.NullUUID{UUID: userID, Valid: true}
	audit.LogAction(a.distributor, database.MessagingAuditActionTypeAccountDeletion, targetID, nil, r, a.logger)

	return nil
}

// ToggleBlockUser handles blocking/unblocking
func (a *AdminService) ToggleBlockUser(ctx context.Context, r *http.Request, userID uuid.UUID, block bool) (*database.IdentityUser, error) {
	var err error
	var action database.MessagingAuditActionType
	var status string
	var user database.IdentityUser

	if block {
		user, err = a.queries.SetUserStatus(ctx, database.SetUserStatusParams{
			Status: database.IdentityUserStatusBlocked,
			UserID: userID,
		})
		action = database.MessagingAuditActionTypeStatusChange
		status = "blocked"
		_ = a.queries.DeleteAllUserSessions(ctx, userID)
	} else {
		user, err = a.queries.SetUserStatus(ctx, database.SetUserStatusParams{
			Status: database.IdentityUserStatusOffline,
			UserID: userID,
		})
		action = database.MessagingAuditActionTypeStatusChange
		status = "offline"
	}

	if err != nil {
		return nil, err
	}

	audit.LogAction(a.distributor, action, uuid.NullUUID{UUID: userID, Valid: true}, map[string]string{"new_status": status}, r, a.logger)
	return &user, nil
}

// ListSubjects fetches subjects with pagination and search
func (a *AdminService) ListSubjects(ctx context.Context, pageStr, category, searchTerm string) (*SubjectListResult, error) {
	dbSearchTerm := ""
	if strings.TrimSpace(searchTerm) != "" {
		dbSearchTerm = "%" + strings.TrimSpace(searchTerm) + "%"
	}

	total, err := a.queries.CountSubjects(ctx, database.CountSubjectsParams{
		SearchTerm: dbSearchTerm,
		Category: database.NullSubjectsSubjectCategory{
			SubjectsSubjectCategory: database.SubjectsSubjectCategory(category), Valid: category != "",
		},
	})
	if err != nil {
		return nil, err
	}

	pagination := htmlutil.NewPagination(pageStr, subjectsPerPage, total)

	subjects, err := a.queries.ListSubjects(ctx, database.ListSubjectsParams{
		SearchTerm: dbSearchTerm,
		Category: database.NullSubjectsSubjectCategory{
			SubjectsSubjectCategory: database.SubjectsSubjectCategory(category), Valid: category != "",
		},
		Limit:  int32(pagination.Limit),
		Offset: int32(pagination.Offset),
	})
	if err != nil {
		return nil, err
	}

	return &SubjectListResult{
		Subjects:   subjects,
		Pagination: pagination,
		Total:      total,
		SearchTerm: searchTerm,
	}, nil
}

// GetSubjectByID fetches a single subject
func (a *AdminService) GetSubjectByID(ctx context.Context, id uuid.UUID) (database.SubjectsSubject, error) {
	return a.queries.GetSubjectByID(ctx, id)
}

// CreateSubject handles subject creation
func (a *AdminService) CreateSubject(r *http.Request, name, slug, description, category string) (*database.SubjectsSubject, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if slug == "" {
		slug = stringutil.Slugify(name)
	}

	newSubject, err := a.queries.CreateSubject(ctx, database.CreateSubjectParams{
		Name:        name,
		Slug:        slug,
		Description: sql.NullString{String: description, Valid: description != ""},
		Category:    database.SubjectsSubjectCategory(category),
	})
	if err != nil {
		return nil, err
	}

	audit.LogAction(a.distributor, database.MessagingAuditActionTypeSubjectCreated,
		uuid.NullUUID{},
		map[string]string{"action": "create_subject", "name": name},
		r, a.logger)

	return &newSubject, nil
}

// UpdateSubject handles updating subject details
func (a *AdminService) UpdateSubject(r *http.Request, id uuid.UUID, name, slug, description, category string, version int32) (*database.SubjectsSubject, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	current, err := a.GetSubjectByID(ctx, id)
	if err != nil {
		return nil, err
	}

	updatedSubject, err := a.queries.UpdateSubject(ctx, database.UpdateSubjectParams{
		SubjectID:   id,
		Name:        name,
		Slug:        slug,
		Description: sql.NullString{String: description, Valid: description != ""},
		Category:    database.SubjectsSubjectCategory(category),
		Version:     version,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("subject was modified by another process")
		}
		return nil, err
	}

	audit.LogAction(a.distributor, database.MessagingAuditActionTypeSubjectUpdate,
		uuid.NullUUID{UUID: id, Valid: true},
		map[string]string{
			"old_name": current.Name,
			"new_name": name,
		}, r, a.logger)

	return &updatedSubject, nil
}

// DeleteSubject soft deletes or hard deletes a subject
func (a *AdminService) DeleteSubject(r *http.Request, id uuid.UUID) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := a.queries.DeleteSubject(ctx, id)
	if err != nil {
		return err
	}

	audit.LogAction(a.distributor, database.MessagingAuditActionTypeSubjectRemoved,
		uuid.NullUUID{UUID: id, Valid: true},
		map[string]string{"action": "delete_subject", "subject_id": id.String()}, r, a.logger)

	return nil
}

// GetSystemSettings fetches platform configuration
func (a *AdminService) GetSystemSettings(ctx context.Context) (database.GetSystemSettingsRow, error) {
	settings, err := a.queries.GetSystemSettings(ctx)
	if err != nil {
		return database.GetSystemSettingsRow{}, err
	}
	return settings, nil
}

func (a *AdminService) UpdateSettings(
	adminID uuid.UUID,
	r *http.Request,
	platformfeeStr, minPriceStr, assignmentPriceStr string,
	escrowDays int32, billingCycle, disputeWindow string,
	maxVideoCap, maxGroupCap, maxTutorSubjects, maxActiveGigs int32,
	currency, exchangeRateStr string,
	socialLoginEnabled bool, version int32,
) (database.UpdateSystemSettingsRow, error) {
	ctx := r.Context()

	feeFloat, err := stringutil.ConvertStringToFloat(platformfeeStr)
	if err != nil {
		return database.UpdateSystemSettingsRow{}, err
	}

	minPriceFloat, err := stringutil.ConvertStringToFloat(minPriceStr)
	if err != nil || minPriceFloat < 0 {
		return database.UpdateSystemSettingsRow{}, fmt.Errorf("invalid minimum price format")
	}

	assignmentPriceFloat, err := stringutil.ConvertStringToFloat(assignmentPriceStr)
	if err != nil || assignmentPriceFloat < 0 {
		return database.UpdateSystemSettingsRow{}, fmt.Errorf("invalid assignment base price format")
	}

	exchangeRateFloat, err := stringutil.ConvertStringToFloat(exchangeRateStr)
	if err != nil || exchangeRateFloat <= 0 {
		return database.UpdateSystemSettingsRow{}, fmt.Errorf("invalid exchange rate format")
	}

	decimalFee := feeFloat / 100
	newFee := stringutil.ConvertFloatToString(decimalFee)

	updatedSettings, err := a.queries.UpdateSystemSettings(ctx, database.UpdateSystemSettingsParams{
		PlatformFee:                newFee,
		EscrowDays:                 escrowDays,
		BillingCycleInterval:       billingCycle,
		DisputeWindowInterval:      disputeWindow,
		MinGroupClassPrice:         minPriceStr,
		AssignmentBasePrice:        assignmentPriceStr,
		MaxVideoConferenceCapacity: maxVideoCap,
		MaxGroupClassCapacity:      maxGroupCap,
		MaxTutorSubjects:           maxTutorSubjects,
		MaxActiveGigs:              maxActiveGigs,
		Currency:                   strings.ToUpper(currency),
		ExchangeRateUsdMwk:         exchangeRateStr,
		SocialLoginEnabled:         socialLoginEnabled,
		Version:                    version,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return database.UpdateSystemSettingsRow{}, errutil.ErrEditConflict
		}
		return database.UpdateSystemSettingsRow{}, err
	}

	msg := fmt.Sprintf("Platform settings were updated to version %d by an administrator.", updatedSettings.Version)
	adminIDs, err := a.queries.GetAllAdminUserIDs(ctx)
	if err == nil && len(adminIDs) > 0 {
		notifications.Notify(
			a.distributor,
			adminIDs,
			database.MessagingNotificationTypeGeneric,
			msg,
			a.logger,
			"",
		)
	}

	details := map[string]string{
		"version":           fmt.Sprint(updatedSettings.Version),
		"platform_fee":      updatedSettings.PlatformFee,
		"currency":          updatedSettings.Currency,
		"exchange_rate_mwk": updatedSettings.ExchangeRateUsdMwk,
	}

	audit.LogAction(
		a.distributor,
		database.MessagingAuditActionTypeStatusChange,
		uuid.NullUUID{Valid: false},
		details,
		r,
		a.logger,
		adminID,
	)

	return updatedSettings, nil
}

// GetVariantByID fetches a single subject variant
func (a *AdminService) GetVariantByID(ctx context.Context, id uuid.UUID) (database.GetVariantByIDRow, error) {
	return a.queries.GetVariantByID(ctx, id)
}

func (a *AdminService) CountVariantsForSubject(ctx context.Context, subjectID uuid.UUID) (int64, error) {
	return a.queries.CountVariantsForSubject(ctx, subjectID)
}

type StaffListResult struct {
	Staff      []database.ListStaffProfilesRow
	Total      int64
	SearchTerm string
	NextCursor string
}

// ListStaffProfiles fetches staff members with their permissions using cursor pagination.
func (a *AdminService) ListStaffProfiles(ctx context.Context, cursorStr, searchTerm string) (*StaffListResult, error) {
	dbSearchTerm := strings.TrimSpace(searchTerm)
	limit := int32(totalStaffPerPage)
	params := database.ListStaffProfilesParams{
		SearchTerm: dbSearchTerm,
		LimitParam: limit,
	}

	if last, first, id, ok := decodeUserCursor(cursorStr); ok {
		params.CursorLastName = sql.NullString{String: last, Valid: true}
		params.CursorFirstName = sql.NullString{String: first, Valid: true}
		var uid uuid.NullUUID
		uid.Scan(id)
		params.CursorID = uid
	}

	staff, err := a.queries.ListStaffProfiles(ctx, params)
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(staff) == int(limit) {
		lastU := staff[len(staff)-1]
		nextCursor = encodeUserCursor(lastU.LastName, lastU.FirstName, lastU.UserID.String())
	}

	total, err := a.queries.CountStaffProfiles(ctx, dbSearchTerm)
	if err != nil {
		return nil, err
	}

	return &StaffListResult{
		Staff:      staff,
		Total:      total,
		SearchTerm: searchTerm,
		NextCursor: nextCursor,
	}, nil
}

// GetStaffProfileWithUser fetches a single staff profile for editing.
func (a *AdminService) GetStaffProfileWithUser(ctx context.Context, userID uuid.UUID) (database.GetStaffProfileWithUserRow, error) {
	return a.queries.GetStaffProfileWithUser(ctx, userID)
}

// UpdateStaffPermissions updates the permissions and department for a staff member.
func (a *AdminService) UpdateStaffPermissions(r *http.Request, userID uuid.UUID, department string, verify, dispute, refund bool) (*database.IdentityStaffProfile, error) {
	params := database.UpdateStaffPermissionsParams{
		UserID:            userID,
		Department:        sql.NullString{String: department, Valid: department != ""},
		CanVerifyTutors:   verify,
		CanSettleDisputes: dispute,
		CanRefundPayments: refund,
	}

	updatedProfile, err := a.queries.UpdateStaffPermissions(r.Context(), params)
	if err != nil {
		return nil, err
	}

	targetID := uuid.NullUUID{UUID: userID, Valid: true}
	auditDetails := map[string]string{
		"staff_id": updatedProfile.UserID.String(),
	}

	audit.LogAction(a.distributor, database.MessagingAuditActionTypeProfileUpdate, targetID, auditDetails, r, a.logger)

	return &updatedProfile, nil
}
