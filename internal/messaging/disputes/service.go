package disputes

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/errutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
)

type DisputeService struct {
	queries     *database.Queries
	sm          *scs.SessionManager
	logger      *slog.Logger
	distributor worker.Distributor
}

func NewDisputeService(q *database.Queries, l *slog.Logger, sm *scs.SessionManager, distributor worker.Distributor) *DisputeService {
	return &DisputeService{queries: q, logger: l, sm: sm, distributor: distributor}
}

type CreateDisputeRequest struct {
	InitiatorID   uuid.UUID
	TargetType    database.SupportDisputeTargetType
	TargetID      uuid.UUID
	Reason        database.SupportDisputeReason
	Description   string
	AdminOverride bool
}

func (s *DisputeService) SubmitDispute(r *http.Request, req CreateDisputeRequest) error {
	ctx := r.Context()
	_, err := s.queries.CreateDispute(ctx, database.CreateDisputeParams{
		InitiatorID:   req.InitiatorID,
		TargetType:    req.TargetType,
		TargetID:      req.TargetID,
		Reason:        req.Reason,
		Description:   req.Description,
		AdminOverride: req.AdminOverride,
	})
	if err != nil {
		if isExpired, msg := errutil.IsDisputeWindowExpired(err); isExpired {
			return errors.New(msg)
		}

		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to insert dispute",
			Details: map[string]string{"error": err.Error()},
		})
		return fmt.Errorf("failed to submit the issue report. Please try again")
	}

	parties, _ := s.queries.GetDisputeParties(ctx, database.GetDisputePartiesParams{
		TargetID:   req.TargetID,
		TargetType: req.TargetType,
	})

	var otherPartyID uuid.UUID
	switch req.InitiatorID {
	case parties.ClientID:
		otherPartyID = parties.ProviderID
	case parties.ProviderID:
		otherPartyID = parties.ClientID
	}

	targetDesc := req.TargetType
	switch req.TargetType {
	case database.SupportDisputeTargetTypeBooking:
		targetDesc = "booking"
	case database.SupportDisputeTargetTypeAssignment:
		targetDesc = "assignment gig"
	case database.SupportDisputeTargetTypeMarketplace:
		targetDesc = "marketplace purchase"
	}

	notifications.Notify(s.distributor, []uuid.UUID{req.InitiatorID},
		database.MessagingNotificationTypeDisputeOpened,
		fmt.Sprintf("You have successfully submitted a report regarding this %s. Support will review it shortly.", targetDesc),
		s.logger, "")

	if otherPartyID != uuid.Nil {
		notifications.Notify(s.distributor, []uuid.UUID{otherPartyID},
			database.MessagingNotificationTypeDisputeOpened,
			fmt.Sprintf("A report has been filed regarding a %s you are involved in. Support is currently reviewing the matter.", targetDesc),
			s.logger, "")
	}

	audit.LogAction(s.distributor, database.MessagingAuditActionTypeDisputeResolved,
		uuid.NullUUID{UUID: req.TargetID, Valid: true},
		map[string]string{
			"reporter_id": req.InitiatorID.String(),
			"target_type": string(req.TargetType),
			"target_id":   req.TargetID.String(),
		}, r, s.logger)

	return nil
}
