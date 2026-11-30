// Package auth provides authentication and authorization services,
// including user registration, login, logout, session handling, and superuser initialization.
package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"github.com/sqlc-dev/pqtype"
	"golang.org/x/oauth2"
)

type AuthService struct {
	conn           *sql.DB
	queries        *database.Queries
	Logger         *slog.Logger
	distributor    worker.Distributor
	sessionManager *scs.SessionManager
	googleOauth    *oauth2.Config
	sysCache       *sysconfig.Cache
}

func NewAuthService(conn *sql.DB, queries *database.Queries, logger *slog.Logger, session *scs.SessionManager, gOauth2 *oauth2.Config, w worker.Distributor, cache *sysconfig.Cache) *AuthService {
	return &AuthService{
		conn:           conn,
		queries:        queries,
		Logger:         logger,
		distributor:    w,
		googleOauth:    gOauth2,
		sessionManager: session,
		sysCache:       cache,
	}
}

// CreateSuperUser method registered admin user account
func (s *AuthService) CreateSuperUser(ctx context.Context, cancel context.CancelFunc) {
	defer cancel()

	email := envutil.GetEnvOrFile("SUPERUSER_EMAIL")
	password := envutil.ToggleEnvOrSecret(os.Getenv("SUPERUSER_PASSWORD_FILE"), os.Getenv("SUPERUSER_PASSWORD"))

	hashedPassword, err := securityutils.HashPassword(password)
	if err != nil {
		errutil.LogError(s.Logger, errutil.LogDetails{
			Message: "failed to hash password",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		os.Exit(1)
	}

	adminUser, err := s.queries.GetUserByIdentifier(ctx, sql.NullString{String: email, Valid: true})
	if err != nil && err != sql.ErrNoRows {
		errutil.LogError(s.Logger, errutil.LogDetails{
			Message: "failed to check for superuser",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		os.Exit(1)
	}

	if adminUser.UserID != uuid.Nil {
		errutil.LogInfo(s.Logger, errutil.LogDetails{
			Message: "Superuser already exists",
			Details: map[string]string{
				"error": "nothing more",
			},
		})

		return
	}

	user := database.CreateUserParams{
		FirstName:        "Admin",
		LastName:         "Admin",
		Email:            sql.NullString{String: email, Valid: true},
		Username:         "Admin",
		Gender:           database.IdentityGenderM,
		PasswordHash:     string(hashedPassword),
		Role:             database.IdentityUserRoleAdmin,
		EmailVerified:    false,
		HasLocalPassword: true,
		Timezone:         sql.NullString{String: "Africa/Blantyre", Valid: true},
	}

	resultUser, err := s.queries.CreateUser(ctx, user)
	if err != nil {
		errutil.LogError(s.Logger, errutil.LogDetails{
			Message: "Failed to create superuser",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return
	}

	err = s.queries.SetUserVerified(ctx, resultUser.UserID)
	if err != nil {
		errutil.LogError(s.Logger, errutil.LogDetails{
			Message: "Failed to create superuser",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return
	}

	s.Logger.Info("Superuser created successfully")
}

func (s *AuthService) IsUsernameAvailable(ctx context.Context, username string) (bool, error) {
	exists, err := s.queries.CheckUsernameExists(ctx, username)
	if err != nil {
		return false, err
	}
	return !exists, nil
}

func (s *AuthService) Register(r *http.Request, email, firstName, lastName, username, gender, role, password, educationLevel string, dob time.Time, timezone string) (database.IdentityUser, error) {
	ctx := r.Context()

	hashedPassword, err := securityutils.HashPassword(password)
	if err != nil {
		return database.IdentityUser{}, err
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return database.IdentityUser{}, err
	}
	defer tx.Rollback()
	qtx := s.queries.WithTx(tx)

	user, err := qtx.CreateUser(ctx, database.CreateUserParams{
		FirstName:        stringutil.CapitaliseString(firstName),
		LastName:         stringutil.CapitaliseString(lastName),
		Email:            sql.NullString{String: email, Valid: email != ""},
		Username:         username,
		Gender:           database.IdentityGender(gender),
		DateOfBirth:      dob,
		Role:             database.IdentityUserRole(role),
		PasswordHash:     hashedPassword,
		EmailVerified:    false,
		HasLocalPassword: true,
		Timezone:         sql.NullString{String: timezone, Valid: true},
	})
	if err != nil {
		if err == sql.ErrNoRows {
			return database.IdentityUser{}, errutil.ErrRecordExists
		}
		return database.IdentityUser{}, err
	}

	if user.Role == database.IdentityUserRoleStudent && educationLevel != "" {
		err = qtx.CreateStudentProfile(ctx, database.CreateStudentProfileParams{
			StudentID: user.UserID,
			Level:     database.IdentityEducationLevel(educationLevel),
		})
		if err != nil {
			return database.IdentityUser{}, fmt.Errorf("failed to create student profile: %w", err)
		}
	}

	if user.Role == database.IdentityUserRoleTutor {
		_, err = qtx.UpsertTutorProfile(ctx, database.UpsertTutorProfileParams{
			TutorID:    user.UserID,
			Bio:        sql.NullString{String: "", Valid: false},
			HourlyRate: "0.00",
			Status:     database.TutoringTutorProfileStatusUnstarted,
		})
		if err != nil {
			return database.IdentityUser{}, fmt.Errorf("failed to create tutor profile: %w", err)
		}
	}

	err = tx.Commit()
	if err != nil {
		return database.IdentityUser{}, err
	}

	if user.Email.Valid {
		err = s.SendVerificationEmail(ctx, user.UserID, user.Email.String, user.FirstName)
		if err != nil {
			errutil.LogError(s.Logger, errutil.LogDetails{
				Message: "failed to send verification email",
				Details: map[string]string{
					"error": err.Error(),
				},
			})
		}
		s.sessionManager.Put(ctx, "flash", "Account created! Please check your email to verify your account.")
	} else {
		s.sessionManager.Put(ctx, "flash", "Account successfully created!")
	}

	s.sessionManager.Put(ctx, "flash_type", "success")

	targetID := uuid.NullUUID{UUID: user.UserID, Valid: true}
	audit.LogAction(s.distributor, database.MessagingAuditActionTypeAccountCreation, targetID, nil, r, s.Logger, user.UserID)

	return user, nil
}

func (s *AuthService) RegisterOAuthUser(r *http.Request, email, firstName, lastName, username, gender, role, password, educationLevel string, dob time.Time, timezone string) (database.IdentityUser, error) {
	ctx := r.Context()

	hashedPassword, err := securityutils.HashPassword(password)
	if err != nil {
		return database.IdentityUser{}, err
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return database.IdentityUser{}, err
	}
	defer tx.Rollback()
	qtx := s.queries.WithTx(tx)

	user, err := qtx.CreateUser(ctx, database.CreateUserParams{
		FirstName:        stringutil.CapitaliseString(firstName),
		LastName:         stringutil.CapitaliseString(lastName),
		Email:            sql.NullString{String: email, Valid: email != ""},
		Username:         username,
		Gender:           database.IdentityGender(gender),
		DateOfBirth:      dob,
		Role:             database.IdentityUserRole(role),
		PasswordHash:     hashedPassword,
		EmailVerified:    true,
		HasLocalPassword: false,
		Timezone:         sql.NullString{String: timezone, Valid: true},
	})
	if err != nil {
		if err == sql.ErrNoRows {
			return database.IdentityUser{}, errutil.ErrRecordExists
		}
		return database.IdentityUser{}, err
	}

	if user.Role == database.IdentityUserRoleStudent && educationLevel != "" {
		err = qtx.CreateStudentProfile(ctx, database.CreateStudentProfileParams{
			StudentID: user.UserID,
			Level:     database.IdentityEducationLevel(educationLevel),
		})
		if err != nil {
			return database.IdentityUser{}, fmt.Errorf("failed to create student profile: %w", err)
		}
	}

	if user.Role == database.IdentityUserRoleTutor {
		_, err = qtx.UpsertTutorProfile(ctx, database.UpsertTutorProfileParams{
			TutorID:    user.UserID,
			Bio:        sql.NullString{String: "", Valid: false},
			HourlyRate: "0.00",
			Status:     database.TutoringTutorProfileStatusUnstarted,
		})
		if err != nil {
			return database.IdentityUser{}, fmt.Errorf("failed to create tutor profile: %w", err)
		}
	}

	err = tx.Commit()
	if err != nil {
		return database.IdentityUser{}, err
	}

	targetID := uuid.NullUUID{UUID: user.UserID, Valid: true}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeAccountCreation, targetID, nil, r, s.Logger, user.UserID)

	return user, nil
}

// Login handles standard user login and redirects to student activation if user doesn't exist.
func (s *AuthService) Login(ctx context.Context, identifier, password string, remember bool) (*database.GetUserByIdentifierRow, error) {
	user, err := s.queries.GetUserByIdentifier(ctx, sql.NullString{String: identifier, Valid: true})
	if err != nil {
		return nil, errutil.ErrInvalidCredentials
	}

	if user.IsDeleted {
		return nil, errutil.ErrAcountDeleted
	}

	err = securityutils.VerifyPassword(user.PasswordHash, password)
	if err != nil {
		return nil, errutil.ErrInvalidCredentials
	}

	if user.Status == database.IdentityUserStatusBlocked {
		return nil, errutil.ErrAccountBlocked
	}

	if err := s.createSession(ctx, user.UserID, user.FirstName, user.Email.String, string(user.Role), user.Timezone, user.IsDeleted, user.EmailVerified, remember, user.Status); err != nil {
		return nil, err
	}

	return &user, nil
}

// createSession handles token renewal, session linking, and flash messages.
func (s *AuthService) createSession(ctx context.Context, userID uuid.UUID, firstName, email, role, timezone string, isDeleted, isVerified, remember bool, status database.IdentityUserStatus) error {
	if err := s.sessionManager.RenewToken(ctx); err != nil {
		return err
	}

	token, _, _ := s.sessionManager.Commit(ctx)
	if token != "" {
		err := s.queries.LinkUserSession(ctx, database.LinkUserSessionParams{
			UserID: userID,
			Token:  token,
		})
		if err != nil {
			errutil.LogError(s.Logger, errutil.LogDetails{
				Message: "failed to link user session",
				Details: map[string]string{"userID": userID.String(), "error": err.Error()},
			})
		}
	}

	greeting := stringutil.GreetingMessage()
	welcomeMsg := fmt.Sprintf("%s, %s!", greeting, firstName)
	s.sessionManager.Put(ctx, "flash", welcomeMsg)
	s.sessionManager.Put(ctx, "flash_type", "success")

	loggedInUser := securityutils.User{
		Role:       role,
		UserID:     userID,
		Email:      email,
		Status:     status,
		IsVerified: isVerified,
		IsDeleted:  isDeleted,
		Timezone:   timezone,
	}
	s.sessionManager.Put(ctx, string(securityutils.UserSessionKey), loggedInUser)

	if remember {
		s.sessionManager.RememberMe(ctx, true)
	}

	if status != database.IdentityUserStatusBlocked {
		_, err := s.queries.SetUserStatus(ctx, database.SetUserStatusParams{
			Status: database.IdentityUserStatusOnline,
			UserID: userID,
		})
		if err != nil {
			errutil.LogWarn(s.Logger, errutil.LogDetails{
				Message: "failed to set user status online",
				Details: map[string]string{"userID": userID.String(), "error": err.Error()},
			})
		}
	}

	return nil
}

// Logout destroys the session and updates the user status
func (s *AuthService) Logout(ctx context.Context) error {
	user := s.sessionManager.Get(ctx, string(securityutils.UserSessionKey))
	token := s.sessionManager.Token(ctx)
	userInfo, ok := user.(securityutils.User)

	if err := s.sessionManager.Destroy(ctx); err != nil {
		return err
	}

	if ok && userInfo.UserID != uuid.Nil {
		if token != "" {
			_ = s.queries.UnlinkUserSession(ctx, token)
		}

		count, err := s.queries.CountUserSessions(ctx, userInfo.UserID)
		if err != nil {
			errutil.LogError(
				s.Logger,
				errutil.LogDetails{
					Message: "failed to count remaining sessions",
					Details: map[string]string{
						"error": err.Error(),
					},
				},
			)
		}

		if count == 0 && userInfo.Status == database.IdentityUserStatusBlocked {
			_, err = s.queries.SetUserStatus(ctx, database.SetUserStatusParams{
				Status: database.IdentityUserStatusOffline,
				UserID: userInfo.UserID,
			})
			if err != nil {
				errutil.LogError(
					s.Logger,
					errutil.LogDetails{
						Message: "failed to set user status offline",
						Details: map[string]string{
							"error": err.Error(),
						},
					},
				)
			}
		}
	}

	return nil
}

// SendVerificationEmail generates a token and sends the verification email
func (s *AuthService) SendVerificationEmail(ctx context.Context, userID uuid.UUID, email, firstName string) error {
	hasRecent, err := s.queries.CheckRecentActionToken(ctx, database.CheckRecentActionTokenParams{
		UserID:  userID,
		Purpose: database.IdentityTokenPurposeEmailVerification,
	})
	if err == nil && hasRecent {
		return nil
	}

	tokenPlain, tokenHash := securityutils.GenerateStringAndHash()

	err = s.queries.CreateActionToken(ctx, database.CreateActionTokenParams{
		TokenHash: []byte(tokenHash),
		UserID:    userID,
		Purpose:   database.IdentityTokenPurposeEmailVerification,
		ExpiresAt: time.Now().Add(24 * time.Hour),
		Payload:   pqtype.NullRawMessage{Valid: false},
	})
	if err != nil {
		return err
	}

	verifyLink := fmt.Sprintf("%s/verify-email?token=%s", envutil.GetEnvOrFile("APP_URL"), tokenPlain)

	payload := &worker.EmailPayload{
		TemplateFile: "welcome_verify.tmpl",
		UserID:       userID,
		Recipient:    email,
		Data: map[string]any{
			"FirstName":  firstName,
			"VerifyLink": verifyLink,
			"AppName":    stringutil.ProjectName(),
			"Year":       time.Now().Year(),
			"ExpiresIn":  "24 hours",
		},
	}

	return s.distributor.DistributeSendEmail(ctx, payload)
}

// VerifyEmail processes the token and activates the user
func (s *AuthService) VerifyEmail(ctx context.Context, tokenPlain string) (bool, string, error) {
	tokenHash := sha256.Sum256([]byte(tokenPlain))

	token, err := s.queries.GetActionTokenForUser(ctx, database.GetActionTokenForUserParams{
		TokenHash: tokenHash[:],
		Purpose:   database.IdentityTokenPurposeEmailVerification,
		ExpiresAt: time.Now(),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, "Invalid or expired verification link.", nil
		}
		return false, "System error during verification.", err
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return false, "System error.", err
	}
	defer tx.Rollback()
	qtx := s.queries.WithTx(tx)

	err = qtx.SetUserVerified(ctx, token.UserID)
	if err != nil {
		return false, "Failed to update user status.", err
	}

	err = qtx.DeleteActionToken(ctx, database.DeleteActionTokenParams{
		TokenHash: tokenHash[:],
		UserID:    token.UserID,
	})
	if err != nil {
		return false, "Failed to clean up token.", err
	}

	_ = s.sessionManager.Destroy(ctx)

	return true, "Email successfully verified!", tx.Commit()
}

// ResendVerification triggers a new email for an existing user
func (s *AuthService) ResendVerification(ctx context.Context, email string) error {
	user, err := s.queries.GetUserByIdentifier(ctx, sql.NullString{String: email, Valid: true})
	if err != nil {
		errutil.LogWarn(s.Logger, errutil.LogDetails{
			Message: "a to verify an account from an unregistered email",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return nil
	}

	if user.EmailVerified {
		return nil
	}

	return s.SendVerificationEmail(ctx, user.UserID, email, user.FirstName)
}

func (s *AuthService) RequestPasswordReset(ctx context.Context, email string) error {
	user, err := s.queries.GetUserByIdentifier(ctx, sql.NullString{String: email, Valid: true})
	if err != nil {
		errutil.LogWarn(s.Logger, errutil.LogDetails{
			Message: "a request to reset a password from an unregistered email",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return nil
	}

	hasRecent, err := s.queries.CheckRecentActionToken(ctx, database.CheckRecentActionTokenParams{
		UserID:  user.UserID,
		Purpose: database.IdentityTokenPurposePasswordReset,
	})
	if err == nil && hasRecent {
		return nil
	}

	tokenPlain, tokenHash := securityutils.GenerateStringAndHash()

	err = s.queries.CreateActionToken(ctx, database.CreateActionTokenParams{
		TokenHash: []byte(tokenHash),
		UserID:    user.UserID,
		Purpose:   database.IdentityTokenPurposePasswordReset,
		ExpiresAt: time.Now().Add(30 * time.Minute),
		Payload:   pqtype.NullRawMessage{Valid: false},
	})
	if err != nil {
		return err
	}

	resetLink := fmt.Sprintf("%s/reset-password?token=%s", envutil.GetEnvOrFile("APP_URL"), tokenPlain)

	payload := &worker.EmailPayload{
		TemplateFile: "reset_password.tmpl",
		UserID:       user.UserID,
		Recipient:    email,
		Data: map[string]any{
			"Link":      resetLink,
			"FirstName": user.FirstName,
			"Year":      time.Now().Year(),
			"AppName":   stringutil.ProjectName(),
			"ExpiresIn": "30 minutes",
		},
	}

	err = s.sessionManager.Destroy(ctx)
	if err != nil {
		return err
	}

	return s.distributor.DistributeSendEmail(ctx, payload)
}

func (s *AuthService) ResetPassword(ctx context.Context, tokenPlain, newPassword string) (status bool, err error) {
	tokenHash := sha256.Sum256([]byte(tokenPlain))

	token, err := s.queries.GetActionTokenForUser(ctx, database.GetActionTokenForUserParams{
		TokenHash: tokenHash[:],
		Purpose:   database.IdentityTokenPurposePasswordReset,
		ExpiresAt: time.Now(),
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return false, errutil.ErrRecordNotFound
		default:
			return false, err
		}
	}

	hashedPassword, err := securityutils.HashPassword(newPassword)
	if err != nil {
		return false, err
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	qtx := s.queries.WithTx(tx)

	err = qtx.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{
		PasswordHash:     hashedPassword,
		HasLocalPassword: true,
		UserID:           token.UserID,
	})
	if err != nil {
		return false, err
	}

	err = qtx.DeleteActionToken(ctx, database.DeleteActionTokenParams{
		TokenHash: tokenHash[:],
		UserID:    token.UserID,
	})
	if err != nil {
		return false, err
	}

	return true, tx.Commit()
}
