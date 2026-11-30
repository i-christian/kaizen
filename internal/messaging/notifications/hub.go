// hub.go
package notifications

import (
	"bytes"
	"context"
	"time"

	"qlikrasen/frontend/pkg/topbar"
	"qlikrasen/internal/database"

	"github.com/google/uuid"
)

type client struct {
	userID uuid.UUID
	send   chan []byte
}

type message struct {
	userID  uuid.UUID
	payload []byte
}

type Hub struct {
	clients map[uuid.UUID]map[chan []byte]bool

	register   chan client
	unregister chan client
	sendToUser chan message

	queries *database.Queries
}

func NewHub(q *database.Queries) *Hub {
	return &Hub{
		clients:    make(map[uuid.UUID]map[chan []byte]bool),
		register:   make(chan client),
		unregister: make(chan client),
		sendToUser: make(chan message),
		queries:    q,
	}
}

func (h *Hub) Run() {
	for {
		select {
		case c := <-h.register:
			if h.clients[c.userID] == nil {
				h.clients[c.userID] = make(map[chan []byte]bool)
			}
			h.clients[c.userID][c.send] = true

		case c := <-h.unregister:
			if connections, ok := h.clients[c.userID]; ok {
				if _, exists := connections[c.send]; exists {
					close(c.send)
					delete(connections, c.send)
				}
				if len(connections) == 0 {
					delete(h.clients, c.userID)
				}
			}

		case msg := <-h.sendToUser:
			if connections, ok := h.clients[msg.userID]; ok {
				for sendCh := range connections {
					select {
					case sendCh <- msg.payload:
					default:
						close(sendCh)
						delete(connections, sendCh)
					}
				}
				if len(connections) == 0 {
					delete(h.clients, msg.userID)
				}
			}
		}
	}
}

func (h *Hub) Register(userID uuid.UUID, send chan []byte) {
	h.register <- client{userID: userID, send: send}
}

func (h *Hub) Unregister(userID uuid.UUID, send chan []byte) {
	h.unregister <- client{userID: userID, send: send}
}

// BroadcastUpdate fetches DB data in the caller's goroutine, then passes the rendered HTML to the event loop.
func (h *Hub) BroadcastUpdate(ctx context.Context, userID uuid.UUID) error {
	dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	notifCount, _ := h.queries.GetUnreadNotificationCount(dbCtx, userID)
	chatCount, _ := h.queries.GetTotalUnreadChatMessages(dbCtx, userID)

	buf := new(bytes.Buffer)

	buf.WriteString(`<div id="notif-count" hx-swap-oob="innerHTML">`)
	topbar.NotifBadge(notifCount).Render(ctx, buf)
	buf.WriteString(`</div>`)

	buf.WriteString(`<div id="global-chat-count" hx-swap-oob="innerHTML">`)
	topbar.ChatBadge(chatCount).Render(ctx, buf)
	buf.WriteString(`</div>`)

	h.sendToUser <- message{
		userID:  userID,
		payload: buf.Bytes(),
	}

	return nil
}
