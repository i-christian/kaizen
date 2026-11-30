// Package reviews handles user review service
package reviews

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
)

type ReviewService struct {
	queries *database.Queries
	sm      *scs.SessionManager
	logger  *slog.Logger
}

func NewReviewService(q *database.Queries, l *slog.Logger, sm *scs.SessionManager) *ReviewService {
	return &ReviewService{queries: q, logger: l, sm: sm}
}

type CreateReviewRequest struct {
	ReviewerID  uuid.UUID
	Rating      int32
	Comment     string
	TargetType  database.ReviewsTargetType
	TargetID    uuid.UUID
	ContextType database.ReviewsContextType
	ContextID   uuid.NullUUID
}

func (s *ReviewService) SubmitReview(ctx context.Context, req CreateReviewRequest) error {
	if req.Rating < 1 || req.Rating > 5 {
		return fmt.Errorf("rating must be between 1 and 5")
	}

	if req.ContextID.Valid {
		switch req.ContextType {
		case database.ReviewsContextTypeBooking:
			booking, err := s.queries.GetBookingByID(ctx, req.ContextID.UUID)
			if err != nil {
				return fmt.Errorf("invalid booking reference")
			}
			if booking.StudentID != req.ReviewerID && booking.TutorID != req.ReviewerID {
				return fmt.Errorf("unauthorized to review this 1-on-1 session")
			}

		case database.ReviewsContextTypeAssignment:
			assignment, err := s.queries.GetAssignmentRequest(ctx, req.ContextID.UUID)
			if err != nil {
				return fmt.Errorf("invalid assignment reference")
			}

			isAssignedTutor := assignment.TutorID.Valid && assignment.TutorID.UUID == req.ReviewerID
			if assignment.StudentID != req.ReviewerID && !isAssignedTutor {
				return fmt.Errorf("unauthorized to review this assignment contract")
			}

		case database.ReviewsContextTypePurchase:
			purchase, err := s.queries.GetMarketplacePurchaseByID(ctx, req.ContextID.UUID)
			if err != nil {
				return fmt.Errorf("invalid marketplace purchase reference")
			}
			if purchase.BuyerID != req.ReviewerID {
				return fmt.Errorf("unauthorized to review products you have not bought")
			}

		case database.ReviewsContextTypeGroupClassSession:
			_, err := s.queries.GetGroupSessionByID(ctx, req.ContextID.UUID)
			if err != nil {
				return fmt.Errorf("invalid class session reference")
			}

		default:
			return fmt.Errorf("unsupported target domain evaluation context")
		}
	}

	_, err := s.queries.InsertReview(ctx, database.InsertReviewParams{
		ReviewerID:  req.ReviewerID,
		Rating:      req.Rating,
		Comment:     sql.NullString{String: req.Comment, Valid: req.Comment != ""},
		TargetType:  req.TargetType,
		TargetID:    req.TargetID,
		ContextType: database.NullReviewsContextType{ReviewsContextType: req.ContextType, Valid: req.ContextID.Valid},
		ContextID:   req.ContextID,
	})
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to insert routing review record",
			Details: map[string]string{"error": err.Error()},
		})
		return fmt.Errorf("you have already recorded your feedback for this")
	}

	return nil
}
