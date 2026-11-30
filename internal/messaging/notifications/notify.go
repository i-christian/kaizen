package notifications

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"

	"github.com/google/uuid"
	"github.com/i-christian/pgqueue"
)

// Notify sends a notification to one or many users using a background job.
func Notify(
	d worker.Distributor,
	userIDs []uuid.UUID,
	ntype database.MessagingNotificationType,
	message string,
	logger *slog.Logger,
	link string,
) {
	if len(userIDs) == 0 {
		return
	}

	payload := &worker.NotificationPayload{
		UserIDs: userIDs,
		Type:    ntype,
		Message: message,
		Link:    link,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := d.DistributeCreateNotification(
		ctx,
		payload,
		pgqueue.WithMaxRetries(3),
	)
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to enqueue notification",
			Details: map[string]string{
				"user_count": fmt.Sprintf("%d", len(userIDs)),
				"error":      err.Error(),
			},
		})
	}
}
