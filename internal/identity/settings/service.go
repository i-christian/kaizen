// Package settings contains handlers for changing user profiles
package settings

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"qlikrasen/frontend/pages/settings"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"github.com/sqlc-dev/pqtype"
)

type SettingsService struct {
	usernameChangeWindow uint8
	conn                 *sql.DB
	queries              *database.Queries
	sessionManager       *scs.SessionManager
	logger               *slog.Logger
	worker               worker.Distributor
}

func NewSettingsService(conn *sql.DB, queries *database.Queries, logger *slog.Logger, s *scs.SessionManager, w worker.Distributor, changeWin uint8) *SettingsService {
	return &SettingsService{
		conn:                 conn,
		usernameChangeWindow: changeWin,
		queries:              queries,
		logger:               logger,
		sessionManager:       s,
		worker:               w,
	}
}

func (s *SettingsService) Get(ctx context.Context, userID uuid.UUID) (database.GetUserDetailsRow, error) {
	dbUser, err := s.queries.GetUserDetails(ctx, userID)
	if err != nil {
		return database.GetUserDetailsRow{}, err
	}
	return dbUser, nil
}

func (s *SettingsService) GetActiveSessions(ctx context.Context, userID uuid.UUID, currentToken string) ([]settings.ActiveSession, error) {
	dbSessions, err := s.queries.GetUserActiveSessions(ctx, userID)
	if err != nil {
		return nil, err
	}

	var sessions []settings.ActiveSession
	for idx := range dbSessions {
		sessions = append(sessions, settings.ActiveSession{
			Token:     dbSessions[idx].Token,
			CreatedAt: dbSessions[idx].CreatedAt,
			Expiry:    dbSessions[idx].Expiry,
			IsCurrent: dbSessions[idx].Token == currentToken,
		})
	}
	return sessions, nil
}

func (s *SettingsService) RevokeSession(ctx context.Context, userID uuid.UUID, token string) error {
	err := s.queries.DeleteUserSession(ctx, database.DeleteUserSessionParams{
		UserID: userID,
		Token:  token,
	})
	if err != nil {
		return err
	}

	err = s.queries.DeleteScsSession(ctx, token)
	return err
}

// GetProfileViewData orchestrates gathering data across Identity and Sub-profile tables
func (s *SettingsService) GetProfileViewData(ctx context.Context, userID uuid.UUID, role string, currentToken string) (settings.ProfileViewData, error) {
	data := settings.ProfileViewData{}

	baseUser, err := s.Get(ctx, userID)
	if err != nil {
		return data, err
	}
	data.User = baseUser

	if role == string(database.IdentityUserRoleStudent) {
		profile, err := s.queries.GetStudentProfile(ctx, userID)
		if err == nil {
			data.Rating, _ = stringutil.ConvertStringToFloat(profile.Rating)
			data.Level = string(profile.Level)
		}
	} else if role == string(database.IdentityUserRoleTutor) {
		profile, err := s.queries.GetTutorProfile(ctx, userID)
		if err == nil {
			data.Rating, _ = stringutil.ConvertStringToFloat(profile.Rating)
		}
	}

	activeSessions, err := s.GetActiveSessions(ctx, userID, currentToken)
	if err == nil {
		data.ActiveSessions = activeSessions
	}

	return data, nil
}

func (s *SettingsService) Update(r *http.Request, userID uuid.UUID, firstName, lastName, gender, phone string, version int32) error {
	ctx := r.Context()

	params := database.UserProfileUpdateParams{
		UserID:    userID,
		FirstName: firstName,
		LastName:  lastName,
		Phone:     sql.NullString{String: phone, Valid: phone != ""},
		Gender:    database.IdentityGender(gender),
		Version:   version,
	}

	err := s.queries.UserProfileUpdate(ctx, params)
	if err != nil {
		return err
	}

	targetID := uuid.NullUUID{UUID: userID, Valid: true}
	audit.LogAction(
		s.worker,
		database.MessagingAuditActionTypeProfileUpdate,
		targetID,
		nil,
		r,
		s.logger,
		userID,
	)

	return nil
}

func (s *SettingsService) UpdateStudentLevel(ctx context.Context, userID uuid.UUID, level string) (*database.TutoringStudentProfile, error) {
	profile, err := s.queries.UpdateStudentLevel(ctx, database.UpdateStudentLevelParams{
		StudentID: userID,
		Level:     database.IdentityEducationLevel(level),
	})
	if err != nil {
		return nil, err
	}

	return &profile, nil
}

func (s *SettingsService) CalculateRemainingDays(lastUpdate time.Time) int {
	var remainingDays int

	if lastUpdate.IsZero() {
		return 0
	}

	elapsed := time.Since(lastUpdate)
	window := time.Duration(s.usernameChangeWindow) * 24 * time.Hour
	if elapsed < window {
		remainingDays = int(math.Ceil((window - elapsed).Hours() / 24))
	}

	return remainingDays
}

// IsUsernameAvailable checks if the provided username is already in use
func (s *SettingsService) IsUsernameAvailable(ctx context.Context, username string) (bool, error) {
	exists, err := s.queries.CheckUsernameExists(ctx, username)
	if err != nil {
		return false, err
	}
	return !exists, nil
}

func (s *SettingsService) UpdateUsername(ctx context.Context, userID uuid.UUID, newUsername string) error {
	user, err := s.Get(ctx, userID)
	if err != nil {
		return err
	}

	if user.UsernameUpdatedAt.Valid {
		remaining := s.CalculateRemainingDays(user.UsernameUpdatedAt.Time)
		if remaining > 0 {
			return fmt.Errorf("please wait %d more days to change your username again", remaining)
		}
	}

	err = s.queries.UpdateUsername(ctx, database.UpdateUsernameParams{
		UserID:   userID,
		Username: newUsername,
	})
	if err != nil {
		if strings.Contains(err.Error(), "identity_users_username_check") {
			return errors.New("this username is reserved or not allowed")
		}
		if strings.Contains(err.Error(), "unique constraint") {
			return errutil.ErrRecordExists
		}
		return err
	}

	return nil
}

// ChangePassword updates an existing local password by verifying the current password first
func (s *SettingsService) ChangePassword(r *http.Request, userID uuid.UUID, currentPassword, newPassword string) error {
	ctx := r.Context()
	user, err := s.queries.GetUserPasswordHash(ctx, userID)
	if err != nil {
		return err
	}

	err = securityutils.VerifyPassword(user.PasswordHash, currentPassword)
	if err != nil {
		return errutil.ErrInvalidCredentials
	}

	passHash, err := securityutils.HashPassword(newPassword)
	if err != nil {
		return err
	}

	err = s.queries.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{
		UserID:           userID,
		PasswordHash:     string(passHash),
		HasLocalPassword: true,
	})
	if err != nil {
		return err
	}

	targetID := uuid.NullUUID{UUID: userID, Valid: true}
	audit.LogAction(s.worker, database.MessagingAuditActionTypePasswordChange, targetID, nil, r, s.logger)

	err = s.sessionManager.Destroy(ctx)
	if err != nil {
		return err
	}

	return nil
}

// SetLocalPassword gives a Google user a real password and flags it as usable
func (s *SettingsService) SetLocalPassword(r *http.Request, userID uuid.UUID, plainPassword string) error {
	ctx := r.Context()

	hash, err := securityutils.HashPassword(plainPassword)
	if err != nil {
		return err
	}

	err = s.queries.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{
		PasswordHash:     string(hash),
		HasLocalPassword: true,
		UserID:           userID,
	})

	targetID := uuid.NullUUID{UUID: userID, Valid: true}
	audit.LogAction(s.worker, database.MessagingAuditActionTypePasswordChange, targetID, nil, r, s.logger)

	return err
}

// RequestEmailChange generates a token and sends the verification email to the NEW address
func (s *SettingsService) RequestEmailChange(ctx context.Context, userID uuid.UUID, newEmail, firstName string) error {
	exists, err := s.queries.CheckEmailExists(ctx, sql.NullString{String: newEmail, Valid: true})
	if err != nil {
		return err
	}
	if exists {
		return errors.New("this email address is already in use")
	}

	hasRecent, err := s.queries.CheckRecentActionToken(ctx, database.CheckRecentActionTokenParams{
		UserID:  userID,
		Purpose: database.IdentityTokenPurposeEmailChange,
	})
	if err == nil && hasRecent {
		return nil
	}

	tokenPlain, tokenHash := securityutils.GenerateStringAndHash()

	payloadData := map[string]string{"new_email": newEmail}
	payloadJSON, err := json.Marshal(payloadData)
	if err != nil {
		return err
	}

	err = s.queries.CreateActionToken(ctx, database.CreateActionTokenParams{
		TokenHash: []byte(tokenHash),
		UserID:    userID,
		Purpose:   database.IdentityTokenPurposeEmailChange,
		ExpiresAt: time.Now().Add(30 * time.Minute),
		Payload:   pqtype.NullRawMessage{RawMessage: payloadJSON, Valid: true},
	})
	if err != nil {
		return err
	}

	verifyLink := fmt.Sprintf("%s/verify-email-change?token=%s", envutil.GetEnvOrFile("APP_URL"), tokenPlain)

	payload := &worker.EmailPayload{
		TemplateFile: "email_change.tmpl",
		UserID:       userID,
		Recipient:    newEmail,
		Data: map[string]any{
			"FirstName":  firstName,
			"VerifyLink": verifyLink,
			"AppName":    stringutil.ProjectName(),
			"Year":       time.Now().Year(),
		},
	}

	return s.worker.DistributeSendEmail(ctx, payload)
}

// ConfirmEmailChange processes the token from the email link and swaps the email
func (s *SettingsService) ConfirmEmailChange(ctx context.Context, tokenPlain string) (bool, string, error) {
	tokenHash := sha256.Sum256([]byte(tokenPlain))

	token, err := s.queries.GetActionTokenForUser(ctx, database.GetActionTokenForUserParams{
		TokenHash: tokenHash[:],
		Purpose:   database.IdentityTokenPurposeEmailChange,
		ExpiresAt: time.Now(),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, "Invalid or expired email change link.", nil
		}
		return false, errutil.ErrGenericError.Error(), err
	}

	if !token.Payload.Valid {
		return false, errutil.ErrGenericError.Error(), nil
	}

	var payloadData map[string]string
	if err := json.Unmarshal(token.Payload.RawMessage, &payloadData); err != nil {
		return false, "Invalid token payload.", err
	}
	newEmail := payloadData["new_email"]

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return false, errutil.ErrGenericError.Error(), err
	}
	defer tx.Rollback()
	qtx := s.queries.WithTx(tx)

	err = qtx.UpdateUserEmail(ctx, database.UpdateUserEmailParams{
		Email:  sql.NullString{String: newEmail, Valid: true},
		UserID: token.UserID,
	})
	if err != nil {
		return false, "Failed to update email address.", err
	}

	err = qtx.DeleteActionToken(ctx, database.DeleteActionTokenParams{
		TokenHash: tokenHash[:],
		UserID:    token.UserID,
	})
	if err != nil {
		return false, "Failed to clean up token.", err
	}

	_ = s.sessionManager.Destroy(ctx)

	return true, "Email address successfully updated!", tx.Commit()
}

func (s *SettingsService) DeleteAccount(r *http.Request, userID uuid.UUID, password string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	user, err := s.queries.GetUserPasswordHash(ctx, userID)
	if err != nil {
		return errutil.ErrUnexpectedError
	}

	if user.Role == database.IdentityUserRoleAdmin || user.Role == database.IdentityUserRoleSupport {
		return fmt.Errorf("can not delete support or admin user")
	}

	err = securityutils.VerifyPassword(user.PasswordHash, password)
	if err != nil {
		return errutil.ErrInvalidCredentials
	}

	pendingCount, err := s.queries.CountUserPendingInvoices(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to check invoice status: %w", err)
	}
	if pendingCount > 0 {
		return fmt.Errorf("cannot delete account: you have %d pending or overdue invoices", pendingCount)
	}

	userFiles, _ := s.queries.GetUserFileIDs(ctx, userID)
	if len(userFiles) > 0 {
		_ = s.queries.SoftDeleteFiles(ctx, database.SoftDeleteFilesParams{
			UploaderID: userID,
			FileIds:    userFiles,
		})
	}

	err = s.queries.SoftDeleteAndAnonymizeUser(ctx, userID)
	if err != nil {
		return errors.Join(errutil.ErrUnexpectedError, err)
	}

	err = s.sessionManager.Destroy(r.Context())
	if err != nil {
		return errors.Join(errutil.ErrUnexpectedError, err)
	}

	err = s.queries.DeleteAllUserSessions(ctx, userID)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to clean up user sessions",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	targetID := uuid.NullUUID{UUID: userID, Valid: true}
	audit.LogAction(s.worker, database.MessagingAuditActionTypeAccountDeletion, targetID, nil, r, s.logger)

	return nil
}
