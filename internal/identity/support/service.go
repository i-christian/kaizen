/*
Package support provides the core business logic and HTTP handlers for the platform's support and moderation team.

It manages:
  - Tutor Application Review: Verifying subjects, qualifications, and backgrounds.
  - User Assistance: General help desk and profile moderation.
  - Financial Tracking: Views and checks finance domain.
  - Dispute Resolution: Managing booking and payment disputes (extensible).
*/
package support

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"qlikrasen/frontend/pages/support"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
)

const (
	verificationsPerPage = 12
	financePerPage       = 12
	disputesPerPage      = 12
	itemsPerPage         = 12
)

type PendingTutorsResult struct {
	Tutors     []database.ListPendingTutorApplicationsRow
	Pagination *htmlutil.Pagination
	Total      int64
}

// SupportService encapsulates support-related state and functions
type SupportService struct {
	distributor    worker.Distributor
	queries        *database.Queries
	logger         *slog.Logger
	conn           *sql.DB
	sessionManager *scs.SessionManager
}

// NewSupportService initializes support state and returns a pointer to SupportService Struct
func NewSupportService(conn *sql.DB, q *database.Queries, l *slog.Logger, scm *scs.SessionManager, dis worker.Distributor) *SupportService {
	return &SupportService{
		distributor:    dis,
		queries:        q,
		logger:         l,
		sessionManager: scm,
		conn:           conn,
	}
}

// GetDashboardStats fetches the aggregated stats for the support dashboard
func (s *SupportService) GetDashboardStats(ctx context.Context) (support.SupportDashStats, error) {
	row, err := s.queries.GetSupportDashboardStats(ctx)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to fetch support dashboard stats",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return support.SupportDashStats{}, err
	}

	return support.SupportDashStats{
		NewTickets:      row.NewTickets,
		AvgResponseTime: row.AvgResponseTime,

		PendingTutors: row.PendingTutors,
		ActiveTutors:  row.ActiveTutors,

		PendingProducts:   row.PendingProducts,
		ActiveClasses:     row.ActiveClasses,
		ActiveAssignments: row.ActiveAssignments,

		TotalEscrow:       row.TotalEscrow,
		PendingPayouts:    row.PendingPayouts,
		OpenDisputes:      row.OpenDisputes,
		CriticalIncidents: row.CriticalIncidents,
	}, nil
}

func (s *SupportService) GetStaffProfile(ctx context.Context, staffID uuid.UUID) (database.GetStaffProfileRow, error) {
	return s.queries.GetStaffProfile(ctx, staffID)
}

func (s *SupportService) IsAuthorizedStaff(ctx context.Context, staffID uuid.UUID) database.GetStaffProfileRow {
	staff, err := s.GetStaffProfile(ctx, staffID)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to get staff profile",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": staffID.String(),
			},
		})

		return database.GetStaffProfileRow{}
	}

	return staff
}

// GetPendingTutors retrieves a paginated list of tutors who have pending subject variants or qualifications
func (s *SupportService) GetPendingTutors(ctx context.Context, pageStr string) (*PendingTutorsResult, error) {
	total, err := s.queries.CountPendingTutorApplications(ctx)
	if err != nil {
		return nil, err
	}

	pagination := htmlutil.NewPagination(pageStr, verificationsPerPage, total)

	tutors, err := s.queries.ListPendingTutorApplications(ctx, database.ListPendingTutorApplicationsParams{
		Limit:  int32(pagination.Limit),
		Offset: int32(pagination.Offset),
	})
	if err != nil {
		return nil, err
	}

	return &PendingTutorsResult{
		Tutors:     tutors,
		Pagination: &pagination,
		Total:      total,
	}, nil
}

type VerifiedTutorsResult struct {
	Tutors     []database.ListVerifiedTutorsRow
	Pagination *htmlutil.Pagination
	Total      int64
	Search     string
}

// GetVerifiedTutors retrieves a paginated, searchable list of verified tutors
func (s *SupportService) GetVerifiedTutors(ctx context.Context, pageStr string, search string) (*VerifiedTutorsResult, error) {
	searchParam := sql.NullString{String: search, Valid: search != ""}

	total, err := s.queries.CountVerifiedTutors(ctx, searchParam)
	if err != nil {
		return nil, err
	}

	pagination := htmlutil.NewPagination(pageStr, verificationsPerPage, total)

	tutors, err := s.queries.ListVerifiedTutors(ctx, database.ListVerifiedTutorsParams{
		Search: searchParam,
		Limit:  int32(pagination.Limit),
		Offset: int32(pagination.Offset),
	})
	if err != nil {
		return nil, err
	}

	return &VerifiedTutorsResult{
		Tutors:     tutors,
		Pagination: &pagination,
		Total:      total,
		Search:     search,
	}, nil
}

// GetTutorApplication fetches the full details of a tutor's application for review
func (s *SupportService) GetTutorApplication(ctx context.Context, tutorID uuid.UUID) ([]database.GetTutorApplicationFullRow, error) {
	return s.queries.GetTutorApplicationFull(ctx, tutorID)
}

// VerifyTutorVariant marks a requested tutor subject variant as verified
func (s *SupportService) VerifyTutorVariant(ctx context.Context, r *http.Request, variantID uuid.UUID) (uuid.UUID, error) {
	tutorID, err := s.queries.VerifyTutorVariant(ctx, variantID)
	if err != nil {
		return uuid.Nil, err
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeProfileUpdate,
		uuid.NullUUID{UUID: variantID, Valid: true},
		map[string]string{
			"module": "tutor_review",
			"action": "verified_subject_variant",
		}, r, s.logger)

	notifications.Notify(s.distributor, []uuid.UUID{tutorID}, database.MessagingNotificationTypeGeneric, "Your new subject has been reviewed and approved.", s.logger, "")

	return tutorID, nil
}

// RejectTutorVariant marks a requested tutor subject variant as rejected and notifies the tutor in-app
func (s *SupportService) RejectTutorVariant(ctx context.Context, r *http.Request, variantID uuid.UUID) error {
	details, err := s.queries.GetSubjectDetailsForNotification(ctx, variantID)
	if err != nil {
		return err
	}

	tutorID, err := s.queries.RejectTutorVariant(ctx, variantID)
	if err != nil {
		return err
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeProfileUpdate,
		uuid.NullUUID{UUID: variantID, Valid: true},
		map[string]string{
			"module": "tutor_review",
			"action": "rejected_subject_variant",
		}, r, s.logger)

	itemName := fmt.Sprintf("%s (%s)", details.SubjectName, details.CurriculumName.String)
	message := fmt.Sprintf("Your subject request for %s did not meet our standards and was rejected. Please review and resubmit.", itemName)

	notifications.Notify(s.distributor, []uuid.UUID{tutorID}, database.MessagingNotificationTypeGeneric, message, s.logger, "")

	return nil
}

// VerifyTutorQualification marks a tutor's uploaded document as verified
func (s *SupportService) VerifyTutorQualification(ctx context.Context, r *http.Request, qualID uuid.UUID) (uuid.UUID, error) {
	tutorID, err := s.queries.VerifyTutorQualification(ctx, qualID)
	if err != nil {
		return uuid.Nil, err
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeProfileUpdate,
		uuid.NullUUID{UUID: qualID, Valid: true},
		map[string]string{
			"module": "tutor_review",
			"action": "verified_qualification_document",
		}, r, s.logger)

	notifications.Notify(s.distributor, []uuid.UUID{tutorID}, database.MessagingNotificationTypeGeneric, "Your qualification document has been verified.", s.logger, "")

	return tutorID, nil
}

// RejectTutorQualification marks a tutor's document as rejected and records the reason, notifying in-app
func (s *SupportService) RejectTutorQualification(ctx context.Context, r *http.Request, qualID uuid.UUID, reason string) error {
	tutorID, err := s.queries.RejectTutorQualification(ctx, database.RejectTutorQualificationParams{
		QualificationID: qualID,
		RejectionReason: sql.NullString{String: reason, Valid: reason != ""},
	})
	if err != nil {
		return err
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeProfileUpdate,
		uuid.NullUUID{UUID: qualID, Valid: true},
		map[string]string{
			"module": "tutor_review",
			"action": "rejected_qualification_document",
			"reason": reason,
		}, r, s.logger)

	message := fmt.Sprintf("Your qualification document was rejected. Reason: %s", reason)
	notifications.Notify(s.distributor, []uuid.UUID{tutorID}, database.MessagingNotificationTypeGeneric, message, s.logger, "")

	return nil
}

func (s *SupportService) FinalizeTutorProfile(ctx context.Context, r *http.Request, tutorID uuid.UUID) error {
	pendingCount, err := s.queries.CheckTutorPendingItems(ctx, tutorID)
	if err != nil {
		return err
	}

	if pendingCount > 0 {
		return errors.New("cannot verify profile: there are still pending subjects or documents")
	}

	err = s.queries.VerifyTutorProfile(ctx, tutorID)
	if err != nil {
		return err
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeProfileUpdate,
		uuid.NullUUID{UUID: tutorID, Valid: true},
		map[string]string{
			"module": "tutor_review",
			"action": "finalized_tutor_profile",
			"status": "verified",
		}, r, s.logger)

	s.sendProfileDecisionEmail(ctx, tutorID, true, "")

	notifications.Notify(s.distributor, []uuid.UUID{tutorID}, database.MessagingNotificationTypeGeneric, "Great news! Your tutor profile has been fully verified.", s.logger, "")

	return nil
}

// RejectTutorProfile handles the overall rejection of a tutor's application
func (s *SupportService) RejectTutorProfile(ctx context.Context, r *http.Request, tutorID uuid.UUID, reason string) error {
	deletedFileIDs, err := s.queries.DeleteTutorProfileAndCleanupFiles(ctx, tutorID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to clean up tutor profile and files: %w", err)
	}

	if len(deletedFileIDs) > 0 {
		errutil.LogInfo(s.logger, errutil.LogDetails{
			Message: "soft-deleted tutor qualification files during profile rejection",
			Details: map[string]string{
				"tutor_id":   tutorID.String(),
				"file_count": fmt.Sprint(len(deletedFileIDs)),
			},
		})
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeProfileUpdate,
		uuid.NullUUID{UUID: tutorID, Valid: true},
		map[string]string{
			"module": "tutor_review",
			"action": "rejected_tutor_profile",
			"reason": reason,
		}, r, s.logger)

	s.sendProfileDecisionEmail(ctx, tutorID, false, reason)

	notifications.Notify(s.distributor, []uuid.UUID{tutorID}, database.MessagingNotificationTypeGeneric, "Your tutor application has been rejected. Please check your email for details.", s.logger, "")

	return nil
}

// sendProfileDecisionEmail dispatches the final approval/rejection email via the background worker
func (s *SupportService) sendProfileDecisionEmail(ctx context.Context, tutorID uuid.UUID, isApproved bool, reason string) {
	user, err := s.queries.GetUserForNotification(ctx, tutorID)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to fetch user details for tutor notification",
			Details: map[string]string{
				"tutor_id": tutorID.String(),
				"error":    err.Error(),
			},
		})
		return
	}

	if !user.Email.Valid {
		errutil.LogWarn(s.logger, errutil.LogDetails{
			Message: "skipping tutor notification: user has no email address",
			Details: map[string]string{"tutor_id": tutorID.String()},
		})
		return
	}

	payload := &worker.EmailPayload{
		TemplateFile: "tutor_feedback.tmpl",
		UserID:       tutorID,
		Recipient:    user.Email.String,
		Data: map[string]any{
			"FirstName":     user.FirstName,
			"IsApproved":    isApproved,
			"Reason":        reason,
			"DashboardLink": fmt.Sprintf("%s/login", envutil.GetEnvOrFile("APP_URL")),
			"Year":          time.Now().Year(),
			"AppName":       stringutil.ProjectName(),
		},
	}

	err = s.distributor.DistributeSendEmail(ctx, payload)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to distribute tutor review email to worker",
			Details: map[string]string{
				"tutor_id": tutorID.String(),
				"error":    err.Error(),
			},
		})
	}
}

func (s *SupportService) GetFinanceTransactions(ctx context.Context, cursorStr string, filter support.FinanceFilter) (*support.FinanceTransactionsResult, error) {
	var status database.NullPaymentsPaymentStatus
	if filter.Status != "" {
		status = database.NullPaymentsPaymentStatus{
			PaymentsPaymentStatus: database.PaymentsPaymentStatus(filter.Status),
			Valid:                 true,
		}
	}

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID
	limit := int32(financePerPage)

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	txs, err := s.queries.ListAllTransactions(ctx, database.ListAllTransactionsParams{
		Status:     status,
		Search:     filter.Search,
		Limit:      limit,
		CursorTime: cursorTime,
		CursorID:   cursorID,
	})

	var nextCursor string
	if len(txs) == int(limit) {
		last := txs[len(txs)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.TransactionID.String())
	}

	return &support.FinanceTransactionsResult{Transactions: txs, NextCursor: nextCursor}, err
}

func (s *SupportService) GetTransactionDetail(ctx context.Context, id uuid.UUID) (database.GetTransactionDetailRow, error) {
	return s.queries.GetTransactionDetail(ctx, id)
}

func (s *SupportService) GetFinanceWithdrawals(ctx context.Context, cursorStr string, filter support.FinanceFilter) (*support.FinanceWithdrawalsResult, error) {
	var status database.NullWalletWithdrawalStatus
	if filter.Status != "" {
		status = database.NullWalletWithdrawalStatus{
			WalletWithdrawalStatus: database.WalletWithdrawalStatus(filter.Status),
			Valid:                  true,
		}
	}

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID
	limit := int32(financePerPage)

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	ws, err := s.queries.ListAllWithdrawals(ctx, database.ListAllWithdrawalsParams{
		Status:     status,
		Search:     filter.Search,
		Limit:      limit,
		CursorTime: cursorTime,
		CursorID:   cursorID,
	})

	var nextCursor string
	if len(ws) == int(limit) {
		last := ws[len(ws)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.WithdrawalID.String())
	}

	return &support.FinanceWithdrawalsResult{Withdrawals: ws, NextCursor: nextCursor}, err
}

func (s *SupportService) GetWithdrawalDetail(ctx context.Context, id uuid.UUID) (database.GetWithdrawalDetailRow, error) {
	return s.queries.GetWithdrawalDetail(ctx, id)
}

func (s *SupportService) ToggleUserFreeze(r *http.Request, targetUserID uuid.UUID, shouldFreeze bool) (err error) {
	ctx := r.Context()

	actor, ok := securityutils.GetUserFromContext(ctx)
	if !ok {
		return errutil.ErrNotPermitted
	}

	staff := s.IsAuthorizedStaff(ctx, actor.UserID)
	if !staff.CanRefundPayments {
		return errutil.ErrNotPermitted
	}

	var actionType database.MessagingAuditActionType
	if shouldFreeze {
		_, err = s.queries.FreezeAccount(ctx, targetUserID)
		actionType = database.MessagingAuditActionTypeAccountFrozen
	} else {
		_, err = s.queries.UnfreezeAccount(ctx, targetUserID)
		actionType = database.MessagingAuditActionTypeAccountUnfrozen
	}

	if err != nil {
		return fmt.Errorf("failed to update account freeze status: %w", err)
	}

	details := map[string]string{
		"target_user_id": targetUserID.String(),
		"action":         fmt.Sprintf("set_frozen_%t", shouldFreeze),
		"staff_dept":     staff.Department.String,
	}

	audit.LogAction(
		s.distributor,
		actionType,
		uuid.NullUUID{UUID: targetUserID, Valid: true},
		details,
		r,
		s.logger, actor.UserID,
	)

	return nil
}

// GetAccountStatus checks if the account is currently frozen
func (s *SupportService) GetAccountStatus(ctx context.Context, userID uuid.UUID) (bool, error) {
	balance, err := s.queries.GetWalletBalance(ctx, userID)
	if err != nil {
		return false, err
	}
	return balance.IsFrozen, nil
}

type ClassesResult struct {
	Classes    []database.ListAllGroupClassesForSupportRow
	NextCursor string
}

// GetClasses retrieves cursor-paginated, system-wide group classes for support monitoring
func (s *SupportService) GetClasses(ctx context.Context, cursorStr string, filter support.ClassesFilter) (*ClassesResult, error) {
	var status database.NullTutoringClassStatus
	if filter.Status != "" {
		status = database.NullTutoringClassStatus{
			TutoringClassStatus: database.TutoringClassStatus(filter.Status),
			Valid:               true,
		}
	}

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	limit := int32(itemsPerPage)
	classes, err := s.queries.ListAllGroupClassesForSupport(ctx, database.ListAllGroupClassesForSupportParams{
		Status:     status,
		Search:     filter.Search,
		CursorTime: cursorTime,
		CursorID:   cursorID,
		Limit:      limit,
	})
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(classes) == int(limit) {
		last := classes[len(classes)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.ClassID.String())
	}

	return &ClassesResult{Classes: classes, NextCursor: nextCursor}, nil
}

type AssignmentsResult struct {
	Assignments []database.ListAssignmentsForSupportRow
	NextCursor  string
}

// GetAssignments fetches a cursor-paginated list of platform assignments
func (s *SupportService) GetAssignments(ctx context.Context, cursorStr string, filter support.AssignmentFilter) (*AssignmentsResult, error) {
	var status database.NullAssignmentsRequestStatus
	if filter.Status != "" {
		status = database.NullAssignmentsRequestStatus{
			AssignmentsRequestStatus: database.AssignmentsRequestStatus(filter.Status),
			Valid:                    true,
		}
	}

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	limit := int32(itemsPerPage)
	assignments, err := s.queries.ListAssignmentsForSupport(ctx, database.ListAssignmentsForSupportParams{
		Status:     status,
		Search:     filter.Search,
		CursorTime: cursorTime,
		CursorID:   cursorID,
		Limit:      limit,
	})
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(assignments) == int(limit) {
		last := assignments[len(assignments)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.RequestID.String())
	}

	return &AssignmentsResult{Assignments: assignments, NextCursor: nextCursor}, nil
}

type BookingsResult struct {
	Bookings   []database.ListBookingsForSupportRow
	NextCursor string
}

func (s *SupportService) GetBookings(ctx context.Context, cursorStr string, filter support.BookingFilter) (*BookingsResult, error) {
	var status database.NullTutoringBookingStatus
	if filter.Status != "" {
		status = database.NullTutoringBookingStatus{
			TutoringBookingStatus: database.TutoringBookingStatus(filter.Status),
			Valid:                 true,
		}
	}

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID
	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	limit := int32(itemsPerPage)
	bookings, err := s.queries.ListBookingsForSupport(ctx, database.ListBookingsForSupportParams{
		Status:     status,
		Search:     filter.Search,
		CursorTime: cursorTime,
		CursorID:   cursorID,
		Limit:      limit,
	})
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(bookings) == int(limit) {
		last := bookings[len(bookings)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.BookingID.String())
	}

	return &BookingsResult{Bookings: bookings, NextCursor: nextCursor}, nil
}

type DisputesResult struct {
	Disputes   []database.ListDisputesRow
	NextCursor string
}

// GetDisputes retrieves a cursor-paginated list of disputes.
func (s *SupportService) GetDisputes(ctx context.Context, cursorStr string, filter support.DisputeFilter) (*DisputesResult, error) {
	var status database.NullSupportDisputeStatus
	if filter.Status != "" {
		status = database.NullSupportDisputeStatus{
			SupportDisputeStatus: database.SupportDisputeStatus(filter.Status),
			Valid:                true,
		}
	}

	var targetType database.NullSupportDisputeTargetType
	if filter.TargetType != "" {
		targetType = database.NullSupportDisputeTargetType{SupportDisputeTargetType: filter.TargetType, Valid: true}
	}

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	limit := int32(disputesPerPage)
	disputes, err := s.queries.ListDisputes(ctx, database.ListDisputesParams{
		Status:     status,
		TargetType: targetType,
		CursorTime: cursorTime,
		CursorID:   cursorID,
		Limit:      limit,
	})
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(disputes) == int(limit) {
		last := disputes[len(disputes)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.DisputeID.String())
	}

	return &DisputesResult{Disputes: disputes, NextCursor: nextCursor}, nil
}

// GetDisputeDetail fetches a single dispute's details.
func (s *SupportService) GetDisputeDetail(ctx context.Context, id uuid.UUID) (database.GetDisputeDetailRow, error) {
	return s.queries.GetDisputeDetail(ctx, id)
}

// ResolveDispute handles the state change of a dispute, validating permissions,
// managing optimistic locks, and executing complex internal refunds.
func (s *SupportService) ResolveDispute(ctx context.Context, r *http.Request, adminID uuid.UUID, params database.ResolveDisputeParams) error {
	staff := s.IsAuthorizedStaff(ctx, adminID)
	if !staff.CanSettleDisputes {
		return errors.New("unauthorized: you do not have permission to resolve disputes")
	}
	if params.RefundAmount.String != "0" && !staff.CanRefundPayments {
		return errors.New("unauthorized: you do not have permission to resolve this dispute with a refund")
	}

	currentDispute, err := s.queries.GetDisputeDetail(ctx, params.DisputeID)
	if err != nil {
		return fmt.Errorf("failed to check current dispute state: %w", err)
	}
	if currentDispute.Status == database.SupportDisputeStatusResolvedRefund || currentDispute.Status == database.SupportDisputeStatusResolvedDismissed {
		return errutil.ErrEditConflict
	}

	if params.RefundAmount.Valid && params.RefundAmount.String != "" && params.RefundAmount.String != "0" {
		refundVal, _ := stringutil.ConvertStringToFloat(params.RefundAmount.String)
		priceVal, _ := stringutil.ConvertStringToFloat(currentDispute.TargetPrice)
		if refundVal > priceVal {
			return errors.New("validation failed: refund amount exceeds the target entity's maximum allowed price")
		}
	}

	params.AssignedAdminID = uuid.NullUUID{UUID: adminID, Valid: true}

	updatedDispute, err := s.queries.ResolveDispute(ctx, params)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errutil.ErrEditConflict
		}
		return err
	}

	isRefundStatus := params.Status == database.SupportDisputeStatusResolvedRefund || params.Status == database.SupportDisputeStatusResolvedPartial

	if isRefundStatus && params.RefundAmount.Valid && params.RefundAmount.String != "" && params.RefundAmount.String != "0" {
		txID, err := s.queries.GetPaidTransactionForTarget(ctx, updatedDispute.TargetID)
		if err != nil {
			return fmt.Errorf("could not locate original payment transaction for refund: %w", err)
		}

		err = s.queries.ExecuteInternalRefund(ctx, database.ExecuteInternalRefundParams{
			TransactionID: txID,
			CreatedAt:     stringutil.ExtractTimeFromUUIDv7(txID),
			RefundAmount:  params.RefundAmount.String,
			Reason:        fmt.Sprintf("Dispute Resolution: %s", params.DisputeID.String()),
		})
		if err != nil {
			return fmt.Errorf("failed to process internal refund: %w", err)
		}
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeDisputeResolved,
		uuid.NullUUID{UUID: params.DisputeID, Valid: true},
		map[string]string{
			"admin_id":      adminID.String(),
			"status":        string(params.Status),
			"refund_amount": params.RefundAmount.String,
		}, r, s.logger)

	parties, _ := s.queries.GetDisputeParties(ctx, database.GetDisputePartiesParams{
		TargetID:   updatedDispute.TargetID,
		TargetType: updatedDispute.TargetType,
	})

	actionTaken := "resolved"
	if params.Status == database.SupportDisputeStatusUnderReview {
		actionTaken = "started reviewing"
	}

	targetDesc := updatedDispute.TargetType
	switch updatedDispute.TargetType {
	case database.SupportDisputeTargetTypeBooking:
		targetDesc = "booking"
	case database.SupportDisputeTargetTypeAssignment:
		targetDesc = "assignment gig"
	case database.SupportDisputeTargetTypeMarketplace:
		targetDesc = "marketplace purchase"
	}

	resolutionMsg := fmt.Sprintf("Support has %s your dispute regarding a %s. \nStatus: %s. \nNotes: %s", actionTaken,
		targetDesc,
		string(params.Status),
		params.ResolutionNotes.String)

	var usersToNotify []uuid.UUID
	if parties.ClientID != uuid.Nil {
		usersToNotify = append(usersToNotify, parties.ClientID)
	}
	if parties.ProviderID != uuid.Nil {
		usersToNotify = append(usersToNotify, parties.ProviderID)
	}

	notifications.Notify(s.distributor, usersToNotify, database.MessagingNotificationTypeGeneric, resolutionMsg, s.logger, "")

	return nil
}

type TicketsResult struct {
	Tickets    []database.ListSupportTicketsRow
	NextCursor string
}

// GetTickets retrieves a cursor-paginated list of support tickets.
func (s *SupportService) GetTickets(ctx context.Context, cursorStr, statusFilter string) (*TicketsResult, error) {
	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	limit := int32(20)
	tickets, err := s.queries.ListSupportTickets(ctx, database.ListSupportTicketsParams{
		Status:     database.NullSupportTicketStatus{SupportTicketStatus: database.SupportTicketStatus(statusFilter), Valid: statusFilter != ""},
		CursorTime: cursorTime,
		CursorID:   cursorID,
		Limit:      limit,
	})
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(tickets) == int(limit) {
		last := tickets[len(tickets)-1]
		nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.TicketID.String())
	}

	return &TicketsResult{Tickets: tickets, NextCursor: nextCursor}, nil
}

// GetTicketDetail fetches a single ticket's details and automatically marks it as read if it is new.
func (s *SupportService) GetTicketDetail(ctx context.Context, ticketID uuid.UUID) (database.GetSupportTicketRow, error) {
	createdAt := stringutil.ExtractTimeFromUUIDv7(ticketID)

	ticket, err := s.queries.GetSupportTicket(ctx, database.GetSupportTicketParams{
		TicketID:  ticketID,
		CreatedAt: createdAt,
	})
	if err != nil {
		return ticket, err
	}

	if ticket.Status == database.SupportTicketStatusNew {
		_ = s.queries.UpdateTicketStatus(ctx, database.UpdateTicketStatusParams{
			Status:    database.SupportTicketStatusRead,
			TicketID:  ticket.TicketID,
			CreatedAt: ticket.CreatedAt,
		})
		ticket.Status = database.SupportTicketStatusRead
	}

	return ticket, nil
}

// UpdateTicketStatus updates the resolution status of a support ticket.
func (s *SupportService) UpdateTicketStatus(ctx context.Context, ticketID uuid.UUID, status string) error {
	createdAt := stringutil.ExtractTimeFromUUIDv7(ticketID)

	return s.queries.UpdateTicketStatus(ctx, database.UpdateTicketStatusParams{
		Status:    database.SupportTicketStatus(status),
		TicketID:  ticketID,
		CreatedAt: createdAt,
	})
}
