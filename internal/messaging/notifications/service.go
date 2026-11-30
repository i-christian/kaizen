// Package notifications provides user notification services,
// including listing, viewing, updating, and deleting notifications.
package notifications

import (
	"context"
	"database/sql"
	"time"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/htmlutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
)

const NotificationsPerPage = 10

type NotificationListResult struct {
	Notifications []database.ListUserNotificationsRow
	NextCursor    string
}

type NotificationService struct {
	queries        *database.Queries
	sessionManager *scs.SessionManager
}

func NewNotificationService(queries *database.Queries, s *scs.SessionManager) *NotificationService {
	return &NotificationService{
		queries:        queries,
		sessionManager: s,
	}
}

func (s *NotificationService) CountNotifications(
	ctx context.Context,
	userID uuid.UUID,
	filter string,
) (int64, sql.NullBool, error) {
	isRead := sql.NullBool{Valid: false}

	switch filter {
	case "read":
		isRead = sql.NullBool{Bool: true, Valid: true}
	case "unread":
		isRead = sql.NullBool{Bool: false, Valid: true}
	}

	total, err := s.queries.CountUserNotifications(ctx, database.CountUserNotificationsParams{
		UserID:      userID,
		IsReadParam: isRead,
	})
	if err != nil {
		return 0, isRead, err
	}

	return total, isRead, nil
}

func (s *NotificationService) ListNotifications(
	ctx context.Context,
	userID uuid.UUID,
	isRead sql.NullBool,
	limit int,
	cursorStr string,
) (*NotificationListResult, error) {
	params := database.ListUserNotificationsParams{
		UserID:      userID,
		IsReadParam: isRead,
		LimitParam:  int32(limit),
	}

	if cursorTime, cursorID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		params.CursorCreatedAt = sql.NullTime{Time: cursorTime, Valid: true}

		var uid uuid.NullUUID
		uid.Scan(cursorID)
		params.CursorID = uid
	}

	notifs, err := s.queries.ListUserNotifications(ctx, params)
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(notifs) == limit {
		lastNotif := notifs[len(notifs)-1]
		nextCursor = htmlutil.EncodeCursor(lastNotif.CreatedAt, lastNotif.ID.String())
	}

	return &NotificationListResult{
		Notifications: notifs,
		NextCursor:    nextCursor,
	}, nil
}

func (s *NotificationService) GetNotification(
	ctx context.Context,
	userID, notificationID uuid.UUID,
	createdAt time.Time,
) (database.GetNotificationByIDRow, error) {
	return s.queries.GetNotificationByID(ctx, database.GetNotificationByIDParams{
		ID:        notificationID,
		UserID:    userID,
		CreatedAt: createdAt,
	})
}

func (s *NotificationService) ViewNotification(
	ctx context.Context,
	userID, notificationID uuid.UUID,
	createdAt time.Time,
) (database.GetNotificationByIDRow, error) {
	_ = s.queries.MarkNotificationAsRead(ctx, database.MarkNotificationAsReadParams{
		ID:        notificationID,
		UserID:    userID,
		CreatedAt: createdAt,
	})

	return s.queries.GetNotificationByID(ctx, database.GetNotificationByIDParams{
		ID:     notificationID,
		UserID: userID,
		CreatedAt: createdAt,
	})
}

func (s *NotificationService) BulkMarkRead(
	ctx context.Context,
	userID uuid.UUID,
	notificationIDs []uuid.UUID,
	minCreatedAt time.Time,
) error {
	return s.queries.MarkSelectedNotificationsAsRead(ctx, database.MarkSelectedNotificationsAsReadParams{
		UserID:       userID,
		Ids:          notificationIDs,
		MinCreatedAt: minCreatedAt,
	})
}

func (s *NotificationService) BulkMarkUnread(
	ctx context.Context,
	userID uuid.UUID,
	notificationIDs []uuid.UUID,
	minCreatedAt time.Time,
) error {
	return s.queries.MarkSelectedNotificationsAsUnread(ctx, database.MarkSelectedNotificationsAsUnreadParams{
		UserID:       userID,
		Ids:          notificationIDs,
		MinCreatedAt: minCreatedAt,
	})
}

func (s *NotificationService) BulkDelete(
	ctx context.Context,
	userID uuid.UUID,
	notificationIDs []uuid.UUID,
	minCreatedAt time.Time,
) error {
	return s.queries.DeleteSelectedNotifications(ctx, database.DeleteSelectedNotificationsParams{
		UserID:       userID,
		Ids:          notificationIDs,
		MinCreatedAt: minCreatedAt,
	})
}

func (s *NotificationService) DeleteNotification(
	ctx context.Context,
	userID, notificationID uuid.UUID,
	createdAt time.Time,
) error {
	return s.queries.DeleteNotification(ctx, database.DeleteNotificationParams{
		ID:        notificationID,
		UserID:    userID,
		CreatedAt: createdAt,
	})
}

func (s *NotificationService) UnreadCount(
	ctx context.Context,
	userID uuid.UUID,
) (int64, error) {
	return s.queries.GetUnreadNotificationCount(ctx, userID)
}
