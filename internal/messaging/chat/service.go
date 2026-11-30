// Package chat provides functionality for user simple text direct messaging
package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"qlikrasen/frontend/pages/chat"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/safego"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"github.com/sqlc-dev/pqtype"
)

type ChatService struct {
	rooms       map[uuid.UUID]map[uuid.UUID]*Client
	mutex       sync.Mutex
	queries     *database.Queries
	sm          *scs.SessionManager
	distributor worker.Distributor
	logger      *slog.Logger
	msgProc     *MessageProcessor
	notifHub    *notifications.Hub

	presenceMutex  sync.RWMutex
	connectedUsers map[uuid.UUID]int
}

func NewChatService(q *database.Queries, sm *scs.SessionManager, d worker.Distributor, l *slog.Logger, hub *notifications.Hub) *ChatService {
	msgProc := NewMessageProcessor()
	return &ChatService{
		rooms:          make(map[uuid.UUID]map[uuid.UUID]*Client),
		queries:        q,
		sm:             sm,
		distributor:    d,
		logger:         l,
		msgProc:        msgProc,
		notifHub:       hub,
		connectedUsers: make(map[uuid.UUID]int),
	}
}

const roomsPerPage = 15

type InboxResult struct {
	Rooms      []database.GetUserRoomsRow
	NextCursor string
}

func (s *ChatService) GetInboxRooms(ctx context.Context, userID uuid.UUID, cursorStr string) (*InboxResult, error) {
	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	limit := int32(roomsPerPage)
	rooms, err := s.queries.GetUserRooms(ctx, database.GetUserRoomsParams{
		UserID:     userID,
		CursorTime: cursorTime,
		CursorID:   cursorID,
		LimitVal:   limit,
	})
	if err != nil {
		return nil, err
	}

	var nextCursor string
	if len(rooms) == int(limit) {
		last := rooms[len(rooms)-1]
		nextCursor = htmlutil.EncodeCursor(last.LastMessageAt, last.RoomID.String())
	}

	return &InboxResult{
		Rooms:      rooms,
		NextCursor: nextCursor,
	}, nil
}

func (s *ChatService) TogglePin(ctx context.Context, userID, roomID uuid.UUID) error {
	return s.queries.ToggleRoomPin(ctx, database.ToggleRoomPinParams{
		UserID: userID,
		RoomID: roomID,
	})
}

// GetOrCreateRoom finds an existing room between two users or creates a new one
func (s *ChatService) GetOrCreateRoom(ctx context.Context, currentUserID, targetUserID uuid.UUID) (uuid.UUID, error) {
	roomID, err := s.queries.GetOrCreateDirectRoom(ctx, database.GetOrCreateDirectRoomParams{
		UserA: currentUserID,
		UserB: targetUserID,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to initialize direct room: %w", err)
	}

	return roomID, nil
}

// GetOrCreateSupportRoom finds an available support agent and initializes a chat
func (s *ChatService) GetOrCreateSupportRoom(ctx context.Context, studentID uuid.UUID) (uuid.UUID, error) {
	supportAgentID, err := s.queries.GetRandomSupportAgentID(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("no support agents available: %w", err)
	}

	roomID, err := s.queries.GetOrCreateDirectRoom(ctx, database.GetOrCreateDirectRoomParams{
		UserA: studentID,
		UserB: supportAgentID,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to initialize support room: %w", err)
	}

	return roomID, nil
}

// GetRoomHistory fetches existing messages and marks them as read upon entry
func (s *ChatService) GetRoomHistory(ctx context.Context, roomID, userID uuid.UUID) (views []chat.MessageView, partnerName, lastSeenStr string, isOnline bool, isPinned bool, err error) {
	err = s.queries.MarkRoomMessagesAsRead(ctx, database.MarkRoomMessagesAsReadParams{
		RoomID: roomID,
		UserID: userID,
	})
	if err != nil {
		errutil.LogWarn(s.logger, errutil.LogDetails{
			Message: "failed to mark messages as read",
			Details: map[string]string{
				"error": err.Error(),
				"room":  roomID.String(),
			},
		})
	}

	isPinned, _ = s.queries.CheckRoomPinStatus(ctx, database.CheckRoomPinStatusParams{
		RoomID: roomID,
		UserID: userID,
	})

	partnerInfo, err := s.queries.GetRoomPartnerInfo(ctx, database.GetRoomPartnerInfoParams{
		RoomID: roomID,
		UserID: userID,
	})
	if err != nil {
		partnerName = "Chat"
	} else {
		partnerName = partnerInfo.Username
	}

	msgs, err := s.queries.GetRoomMessages(ctx, database.GetRoomMessagesParams{
		RoomID:    roomID,
		UserID:    userID,
		LimitVal:  50,
		OffsetVal: 0,
	})
	if err != nil {
		return nil, "", "", false, false, err
	}

	for idx := range msgs {
		views = append(views, chat.MessageView{
			Content:       msgs[idx].Content,
			TimeStr:       stringutil.FormatChatTime(msgs[idx].CreatedAt),
			IsCurrentUser: msgs[idx].SenderID == userID,
			IsRead:        msgs[idx].IsRead.Bool,
		})
	}

	isOnline = s.IsUserOnline(partnerInfo.UserID)
	if !isOnline {
		if partnerInfo.LastSeen.Valid {
			lastSeenStr = stringutil.FormatLastSeen(partnerInfo.LastSeen.Time)
		}
	}

	return views, partnerName, lastSeenStr, isOnline, isPinned, nil
}

// WebSocket handles the full duplex connection and manages the read/write pumps.
func (s *ChatService) WebSocket(w http.ResponseWriter, r *http.Request, roomID, userID uuid.UUID) {
	isMember, err := s.queries.CheckRoomMembership(r.Context(), database.CheckRoomMembershipParams{
		RoomID: roomID,
		UserID: userID,
	})
	if err != nil || !isMember {
		errutil.UnauthorisedResponse(w)
		return
	}

	ip, _ := securityutils.GetIPAddress(r)

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.logger.Error("failed to upgrade websocket", "err", err)
		return
	}

	client := &Client{
		srv:    s,
		roomID: roomID,
		userID: userID,
		conn:   conn,
		send:   make(chan []byte, 256),
		ip:     ip,
	}

	s.Register(client)
	defer s.Unregister(roomID, userID)

	safego.Run(s.logger, func() { client.writePump() })
	client.readPump()
}

// ProcessClientMessage handles all incoming signals from a specific client's read pump.
func (s *ChatService) ProcessClientMessage(client *Client, action, content string) {
	ctx := context.Background()

	if action != "" {
		switch action {
		case "typing":
			s.BroadcastTyping(ctx, client.roomID, client.userID, true)
		case "stop-typing":
			s.BroadcastTyping(ctx, client.roomID, client.userID, false)
		case "read":
			_ = s.queries.MarkRoomMessagesAsRead(ctx, database.MarkRoomMessagesAsReadParams{
				RoomID: client.roomID,
				UserID: client.userID,
			})
		}
		return
	}

	if len(content) > 1024 {
		content = content[:1024]
	}

	if content == "" {
		return
	}

	s.BroadcastTyping(ctx, client.roomID, client.userID, false)

	content = redactContactInfo(content)

	safeContent, wasProfane := s.msgProc.PrepareMessage(content)
	if wasProfane {
		s.logProfanity(client, content)
	}

	msg, err := s.queries.InsertMessage(ctx, database.InsertMessageParams{
		RoomID:   client.roomID,
		SenderID: client.userID,
		Content:  safeContent,
	})
	if err != nil {
		s.logger.Error("failed to save message", "err", err)
		return
	}

	s.BroadcastMessage(ctx, client.roomID, msg)

	safego.Run(s.logger, func() {
		recipientID, err := s.getRecipientID(context.Background(), client.roomID, client.userID)
		if err != nil {
			errutil.LogError(s.logger, errutil.LogDetails{
				Message: "failed to find recipient for hub update",
				Details: map[string]string{
					"error":   err.Error(),
					"room_id": client.roomID.String(),
				},
			})
			return
		}

		s.notifHub.BroadcastUpdate(context.Background(), recipientID)
	})
}

func (s *ChatService) BroadcastMessage(ctx context.Context, roomID uuid.UUID, msg database.MessagingMessage) {
	s.mutex.Lock()
	clients := s.rooms[roomID]
	s.mutex.Unlock()

	for recipientID, client := range clients {
		view := chat.MessageView{
			Content:       msg.Content,
			TimeStr:       stringutil.FormatChatTime(msg.CreatedAt),
			IsCurrentUser: recipientID == msg.SenderID,
			IsRead:        msg.IsRead.Bool,
		}

		component := chat.ChatMessage(view)
		msgHTML, err := htmlutil.RenderToString(ctx, component)
		if err != nil {
			continue
		}

		payload := fmt.Sprintf(`<div id="chat-history" hx-swap-oob="beforeend">%s</div>`, msgHTML)

		count, err := s.queries.CountUnreadMessages(ctx, database.CountUnreadMessagesParams{
			RoomID: roomID,
			UserID: recipientID,
		})

		if err == nil && count > 0 {
			badgeHTML := fmt.Sprintf(`
				<span id="unread-badge-%s" hx-swap-oob="outerHTML" class="hidden md:flex items-center justify-center min-w-[20px] h-5 px-1.5 bg-indigo-600 text-white text-[10px] font-bold rounded-full">%d</span>`,
				roomID, count,
			)
			payload += badgeHTML
		}

		client.send <- []byte(payload)
	}
}

func (s *ChatService) BroadcastTyping(ctx context.Context, roomID, userID uuid.UUID, isTyping bool) {
	s.mutex.Lock()
	clients := s.rooms[roomID]
	s.mutex.Unlock()

	for recipientID, client := range clients {
		if recipientID == userID {
			continue
		}

		indicator := `<div id="typing-indicator" hx-swap-oob="innerHTML"></div>`
		if isTyping {
			indicator = `<div id="typing-indicator" hx-swap-oob="innerHTML">
    			<span class="flex items-center gap-2 text-xs text-slate-400 animate-pulse">
        			typing...
    			</span>
			</div>`
		}

		client.send <- []byte(indicator)
	}
}

func (s *ChatService) Register(client *Client) {
	s.mutex.Lock()
	if s.rooms[client.roomID] == nil {
		s.rooms[client.roomID] = make(map[uuid.UUID]*Client)
	}
	s.rooms[client.roomID][client.userID] = client
	s.mutex.Unlock()

	s.presenceMutex.Lock()
	s.connectedUsers[client.userID]++
	s.presenceMutex.Unlock()

	s.broadcastPresenceToRoom(client.roomID, client.userID, true)
}

func (s *ChatService) Unregister(roomID, userID uuid.UUID) {
	s.mutex.Lock()
	if room, ok := s.rooms[roomID]; ok {
		delete(room, userID)
		if len(room) == 0 {
			delete(s.rooms, roomID)
		}
	}
	s.mutex.Unlock()

	s.presenceMutex.Lock()
	var isCompletelyOffline bool
	if s.connectedUsers[userID] > 0 {
		s.connectedUsers[userID]--
		if s.connectedUsers[userID] == 0 {
			delete(s.connectedUsers, userID)
			isCompletelyOffline = true
		}
	}
	s.presenceMutex.Unlock()

	if isCompletelyOffline {
		s.broadcastPresenceToRoom(roomID, userID, false)

		safego.Run(s.logger, func() {
			err := s.queries.SetUserLastSeen(context.Background(), userID)
			if err != nil {
				errutil.LogError(s.logger, errutil.LogDetails{
					Message: "failed to update last seen",
					Details: map[string]string{
						"error": err.Error(),
					},
				})
			}
		})
	}
}

func (s *ChatService) IsUserOnline(userID uuid.UUID) bool {
	s.presenceMutex.RLock()
	defer s.presenceMutex.RUnlock()
	return s.connectedUsers[userID] > 0
}

// getRecipientID returns the ID of the other person in the room.
func (s *ChatService) getRecipientID(ctx context.Context, roomID, userID uuid.UUID) (uuid.UUID, error) {
	recipientID, err := s.queries.GetRoomRecipient(ctx, database.GetRoomRecipientParams{
		RoomID: roomID,
		UserID: userID,
	})
	if err != nil {
		return uuid.Nil, err
	}
	return recipientID, nil
}

func (s *ChatService) broadcastPresenceToRoom(roomID, triggerUserID uuid.UUID, isOnline bool) {
	s.mutex.Lock()
	clients, ok := s.rooms[roomID]
	s.mutex.Unlock()

	if !ok {
		return
	}

	var badgeHTML, textHTML string
	if isOnline {
		badgeHTML = `<span id="presence-badge" hx-swap-oob="outerHTML" class="absolute bottom-0 right-0 w-3 h-3 bg-emerald-500 border-2 border-white dark:border-slate-900 rounded-full"></span>`
		textHTML = `<span id="presence-text" hx-swap-oob="outerHTML" class="text-xs text-emerald-600 dark:text-emerald-400 font-medium tracking-tight">Active now</span>`
	} else {
		badgeHTML = `<span id="presence-badge" hx-swap-oob="outerHTML" class="absolute bottom-0 right-0 w-3 h-3 bg-slate-300 dark:bg-slate-600 border-2 border-white dark:border-slate-900 rounded-full"></span>`
		textHTML = `<span id="presence-text" hx-swap-oob="outerHTML" class="text-xs text-slate-500 dark:text-slate-400 font-medium tracking-tight">Offline</span>`
	}

	payload := []byte(badgeHTML + textHTML)

	for recipientID, client := range clients {
		if recipientID == triggerUserID {
			continue
		}

		select {
		case client.send <- payload:
		default:
		}
	}
}

func (s *ChatService) logProfanity(client *Client, originalContent string) {
	details := map[string]string{
		"event":            "profanity_detected",
		"original_content": originalContent,
		"room_id":          client.roomID.String(),
	}
	detailsJSON, _ := json.Marshal(details)

	_, err := s.queries.CreateAuditLog(context.Background(), database.CreateAuditLogParams{
		ActorID:    uuid.NullUUID{UUID: client.userID, Valid: true},
		ActionType: database.MessagingAuditActionTypeModerationFlag,
		TargetID:   uuid.NullUUID{UUID: client.roomID, Valid: true},
		Details:    pqtype.NullRawMessage{RawMessage: detailsJSON, Valid: true},
		IpAddress:  sql.NullString{String: client.ip, Valid: true},
	})
	if err != nil {
		s.logger.Error("failed to create audit log", "err", err)
	}
}

func (s *ChatService) ClearRoomHistory(ctx context.Context, roomID, userID uuid.UUID) error {
	return s.queries.ClearChatHistory(ctx, database.ClearChatHistoryParams{
		RoomID: roomID,
		UserID: userID,
	})
}
