package notifications

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"qlikrasen/frontend/pages/notifications"
	"qlikrasen/frontend/pkg/toast"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/safego"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = (pongWait * 9) / 10
	maxMessageSize = 1024
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type NotificationHandler struct {
	service *NotificationService
	hub     *Hub
	logger  *slog.Logger
}

func NewNotificationHandler(service *NotificationService, hub *Hub, logger *slog.Logger) *NotificationHandler {
	return &NotificationHandler{
		service: service,
		hub:     hub,
		logger:  logger,
	}
}

// HandleWS upgrades the HTTP connection and establishes safe Read/Write pumps.
func (h *NotificationHandler) HandleWS(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "failed to upgrade to websocket",
			Details: map[string]string{"error": err.Error()},
		})
		return
	}

	send := make(chan []byte, 256)
	h.hub.Register(user.UserID, send)

	safego.Run(h.logger, func() {
		h.hub.BroadcastUpdate(context.Background(), user.UserID)
	})

	safego.Run(h.logger, func() {
		ticker := time.NewTicker(pingPeriod)
		defer func() {
			ticker.Stop()
			conn.Close()
		}()

		for {
			select {
			case message, ok := <-send:
				conn.SetWriteDeadline(time.Now().Add(writeWait))
				if !ok {
					conn.WriteMessage(websocket.CloseMessage, []byte{})
					return
				}

				w, err := conn.NextWriter(websocket.TextMessage)
				if err != nil {
					return
				}
				w.Write(message)

				n := len(send)
				for range n {
					w.Write([]byte{'\n'})
					w.Write(<-send)
				}

				if err := w.Close(); err != nil {
					return
				}

			case <-ticker.C:
				conn.SetWriteDeadline(time.Now().Add(writeWait))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	})

	defer func() {
		h.hub.Unregister(user.UserID, send)
		conn.Close()
	}()

	conn.SetReadLimit(maxMessageSize)
	conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
}

func (h *NotificationHandler) NotificationPage(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	filter := r.URL.Query().Get("filter")
	if filter == "" {
		filter = "all"
	}

	total, isReadParam, err := h.service.CountNotifications(r.Context(), user.UserID, filter)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "failed to count notifications",
			Details: map[string]string{"error": err.Error()},
		})
		errutil.BadServerErrResponse(w, "Could not retrieve notifications")
		return
	}

	cursorStr := r.URL.Query().Get("cursor")
	limit := NotificationsPerPage

	result, err := h.service.ListNotifications(r.Context(), user.UserID, isReadParam, limit, cursorStr)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "failed to list notifications",
			Details: map[string]string{"error": err.Error()},
		})
		errutil.BadServerErrResponse(w, "Could not retrieve notifications")
		return
	}

	isHxHistory := r.Header.Get("HX-History-Restore-Request") == "true"

	if r.Header.Get("HX-Request") == "true" && cursorStr != "" && !isHxHistory {
		component := notifications.NotificationRows(result.Notifications, result.NextCursor, filter, user.Timezone)
		htmlutil.RenderComponent(w, r, h.service.sessionManager, component)
		return
	}

	props := notifications.NotificationPageProps{
		Notifications:      result.Notifications,
		Filter:             filter,
		NextCursor:         result.NextCursor,
		TotalNotifications: total,
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, notifications.NotificationPage(props, user.Timezone))
}

func (h *NotificationHandler) GetNotification(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	notificationID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid notification ID")
		return
	}

	createdAt := stringutil.ExtractTimeFromUUIDv7(notificationID)

	notif, err := h.service.GetNotification(r.Context(), user.UserID, notificationID, createdAt)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "failed to get notification",
			Details: map[string]string{"error": err.Error()},
		})
		errutil.BadServerErrResponse(w, "Could not retrieve notification")
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, notifications.SingleNotification(
		notif.IsRead, notif.ID, notif.Message, notif.CreatedAt, user.Timezone, notif.Link.String,
	))
}

func (h *NotificationHandler) ViewNotification(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "invalid notification selected")
		return
	}

	createdAt := stringutil.ExtractTimeFromUUIDv7(id)

	notif, err := h.service.ViewNotification(r.Context(), user.UserID, id, createdAt)
	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "failed to view notification",
			Details: map[string]string{"error": err.Error()},
		})
		errutil.BadServerErrResponse(w, errutil.ErrGenericError.Error())
		return
	}

	safego.Run(h.logger, func() {
		h.hub.BroadcastUpdate(context.Background(), user.UserID)
	})

	htmlutil.RenderComponent(w, r, h.service.sessionManager, notifications.ExpandedNotification(
		notif.IsRead, notif.ID, notif.Message, notif.CreatedAt, user.Timezone, notif.Link.String,
	))
}

func (h *NotificationHandler) BulkUpdateNotifications(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, fErr := form.New(r)
	if fErr != nil {
		errutil.BadRequestResponse(w, "Invalid request")
		return
	}

	selections := f.Data["notification_ids"]
	if len(selections) == 0 {
		htmlutil.HtmxRedirect(w, r, r.Referer())
		return
	}

	var notificationIDs []uuid.UUID
	var minCreatedAt time.Time
	isFirstTime := true

	for idx := range selections {
		id, err := uuid.Parse(selections[idx])
		if err != nil {
			errutil.LogError(h.logger, errutil.LogDetails{
				Message: "invalid notification ID in bulk update",
				Details: map[string]string{"id": selections[idx], "error": err.Error()},
			})
			continue
		}

		notificationIDs = append(notificationIDs, id)
		createdAt := stringutil.ExtractTimeFromUUIDv7(id)

		if isFirstTime || createdAt.Before(minCreatedAt) {
			minCreatedAt = createdAt
			isFirstTime = false
		}

	}

	var err error
	var msg string
	switch r.URL.Path {
	case "/notifications/bulk-mark-read":
		err = h.service.BulkMarkRead(r.Context(), user.UserID, notificationIDs, minCreatedAt)
		msg = "Successfully marked notifications as read"
	case "/notifications/bulk-mark-unread":
		err = h.service.BulkMarkUnread(r.Context(), user.UserID, notificationIDs, minCreatedAt)
		msg = "Successfully marked notifications as unread"
	case "/notifications/bulk-delete":
		err = h.service.BulkDelete(r.Context(), user.UserID, notificationIDs, minCreatedAt)
		msg = "Successfully deleted selected notifications"
	default:
		errutil.BadRequestResponse(w, "Invalid action")
		return
	}

	if err != nil {
		errutil.LogError(h.logger, errutil.LogDetails{
			Message: "bulk notification update failed",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusInternalServerError)
		return
	}

	safego.Run(h.logger, func() {
		h.hub.BroadcastUpdate(context.Background(), user.UserID)
	})

	w.Header().Set("HX-Trigger", "refreshNotifications")
	w.WriteHeader(http.StatusOK)
	htmlutil.RenderComponent(w, r, nil, htmlutil.WrapOOB("#toast-container", toast.Toast(msg, "success")))
}
