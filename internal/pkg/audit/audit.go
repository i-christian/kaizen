// Package audit contains a helper function to log audit events
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/google/uuid"
	"github.com/i-christian/pgqueue"
)

// LogAction creates a new audit log entry.
func LogAction(d worker.Distributor, actionType database.MessagingAuditActionType, targetID uuid.NullUUID, details map[string]string, r *http.Request, logger *slog.Logger, actors ...uuid.UUID) {
	var actorID uuid.UUID
	if len(actors) == 0 {
		actor, ok := securityutils.GetUserFromContext(r.Context())
		if !ok {
			errutil.LogError(logger, errutil.LogDetails{
				Message: "failed to add audit log",
				Details: map[string]string{
					"error": errutil.ErrNotPermitted.Error(),
				},
			})
		}

		actorID = actor.UserID
	} else {
		actorID = actors[0]
	}

	ipAddress, _ := securityutils.GetIPAddress(r)

	if details == nil {
		details = map[string]string{
			"details": "No further details provided",
		}
	}
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to add audit log",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	payload := &worker.AuditPayload{
		ActorID:    actorID,
		ActionType: actionType,
		TargetID:   targetID,
		IPAddress:  ipAddress,
		Details:    detailsJSON,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = d.DistributeLogAudit(ctx, payload, pgqueue.WithMaxRetries(2))
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to add audit log",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}
}
