package chat

import (
	"fmt"
	"net/http"

	"qlikrasen/frontend/pages/chat"
	"qlikrasen/frontend/pkg/cards"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/google/uuid"
)

type ChatHandler struct {
	srv *ChatService
}

func NewChatHandler(srv *ChatService) *ChatHandler {
	return &ChatHandler{
		srv: srv,
	}
}

// ListRooms handles the inbox view with pagination
func (h *ChatHandler) ListRooms(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	userTz := user.Timezone
	if userTz == "" {
		userTz = "Africa/Blantyre"
	}

	cursor := r.URL.Query().Get("cursor")

	result, err := h.srv.GetInboxRooms(r.Context(), user.UserID, cursor)
	if err != nil {
		errutil.LogError(h.srv.logger, errutil.LogDetails{
			Message: "failed to fetch inbox rooms",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": user.UserID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to load messages", http.StatusInternalServerError)
		return
	}

	if cursor != "" && r.Header.Get("HX-Request") == "true" {
		htmlutil.RenderComponent(w, r, h.srv.sm, chat.RoomRows(userTz, result.Rooms, result.NextCursor))
		return
	}

	component := chat.InboxPage(user.Role, userTz, result.Rooms, result.NextCursor)
	htmlutil.RenderComponent(w, r, h.srv.sm, component)
}

// TogglePin handles the pin action
func (h *ChatHandler) TogglePin(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	roomID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Wrong room selected", http.StatusBadRequest)
		return
	}

	if err := h.srv.TogglePin(r.Context(), user.UserID, roomID); err != nil {
		errutil.LogError(h.srv.logger, errutil.LogDetails{
			Message: "failed to toggle pin chat",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": user.UserID.String(),
				"room_id": roomID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to pin", http.StatusInternalServerError)
		return
	}

	htmlutil.HtmxRedirect(w, r, r.Referer())
}

// StartDirectChat triggers when a user wants to message someone specific.
func (h *ChatHandler) StartDirectChat(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	targetIDStr := r.PathValue("id")
	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid target user ID.")
		return
	}

	if user.UserID == targetID {
		htmlutil.RenderHTMXError(w, r, "You cannot start a chat with yourself.", http.StatusBadRequest)
		return
	}

	roomID, err := h.srv.GetOrCreateRoom(r.Context(), user.UserID, targetID)
	if err != nil {
		h.srv.logger.Error("failed to create direct chat", "error", err, "user_id", user.UserID, "target_id", targetID)
		errutil.LogError(h.srv.logger, errutil.LogDetails{
			Message: "failed to create direct chat",
			Details: map[string]string{
				"error":     err.Error(),
				"user_id":   user.UserID.String(),
				"target_id": targetID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Unable to start chat right now. Please try again later.", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/chat/room/"+roomID.String(), http.StatusSeeOther)
}

// StartSupportChat triggers when a user clicks "Talk to Support"
func (h *ChatHandler) StartSupportChat(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	roomID, err := h.srv.GetOrCreateSupportRoom(r.Context(), user.UserID)
	if err != nil {
		errutil.LogError(h.srv.logger, errutil.LogDetails{
			Message: "failed to create support chat",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": user.UserID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Support is currently unavailable. Please try again later.", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/chat/room/"+roomID.String(), http.StatusSeeOther)
}

// ShowRoom renders the specific chat room UI
func (h *ChatHandler) ShowRoom(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	roomIDStr := r.PathValue("id")
	roomID, err := uuid.Parse(roomIDStr)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid room ID.")
		return
	}

	messages, partnerName, lastSeen, isOnline, isPinned, err := h.srv.GetRoomHistory(r.Context(), roomID, user.UserID)
	if err != nil {
		h.srv.logger.Error("failed to load room messages", "error", err, "room", roomID)
		errutil.BadServerErrResponse(w, "Failed to load chat history.")
		return
	}

	htmlutil.RenderChatRoom(w, r, h.srv.sm, chat.ChatRoom(roomIDStr, partnerName, lastSeen, isOnline, isPinned, messages))
}

// HandleWS upgrades the connection and passes it to the service
func (h *ChatHandler) HandleWS(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		return
	}

	roomIDStr := r.PathValue("id")
	roomID, err := uuid.Parse(roomIDStr)
	if err != nil {
		return
	}

	h.srv.WebSocket(w, r, roomID, user.UserID)
}

func (h *ChatHandler) ConfirmClearChat(w http.ResponseWriter, r *http.Request) {
	roomIDStr := r.PathValue("id")

	targetURL := fmt.Sprintf("/chat/room/%s/clear", roomIDStr)

	htmlutil.RenderComponent(w, r, nil, cards.DeleteConfirmationCard(targetURL, "chat history", "#chat-history"))
}

func (h *ChatHandler) HandleClearChat(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	roomIDStr := r.PathValue("id")
	roomID, err := uuid.Parse(roomIDStr)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid room ID.")
		return
	}

	err = h.srv.ClearRoomHistory(r.Context(), roomID, user.UserID)
	if err != nil {
		errutil.LogError(h.srv.logger, errutil.LogDetails{
			Message: "failed to clear chat",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": user.UserID.String(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to clear chat", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte(""))
}
