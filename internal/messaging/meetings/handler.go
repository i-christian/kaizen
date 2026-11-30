package meetings

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"qlikrasen/frontend/pages/meetings"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/finutils"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	"github.com/sqlc-dev/pqtype"
)

type MeetingHandler struct {
	service *MeetingService
}

func NewMeetingHandler(s *MeetingService) *MeetingHandler {
	return &MeetingHandler{service: s}
}

func (h *MeetingHandler) JoinMeeting(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	roomID := stringutil.SanitizePlain(r.PathValue("roomID"))
	if roomID == "" {
		errutil.BadRequestResponse(w, "missing room identifier")
		return
	}

	memberCountStr := stringutil.SanitizePlain(r.PathValue("memberCount"))
	if memberCountStr == "" {
		errutil.BadRequestResponse(w, "missing member count")
		return
	}

	memberCount, _ := stringutil.ConvertStringToInt(memberCountStr)

	duration := 3 * time.Hour
	durationStr := r.URL.Query().Get("duration")
	parsedDuration, err := time.ParseDuration(durationStr)
	if err == nil && parsedDuration <= h.service.maxDuration {
		duration = parsedDuration
	}

	subject := stringutil.SanitizePlain(r.URL.Query().Get("subject"))
	if subject == "" {
		subject = "Live Meeting"
	}

	isValid, reason := h.service.ValidateRoomCheck(r.Context(), roomID, memberCount)
	if !isValid {
		h.service.sessionManager.Put(r.Context(), "flash", reason)
		h.service.sessionManager.Put(r.Context(), "flash_type", "error")

		htmlutil.HtmxRedirect(w, r, r.Referer())
		return
	}

	err = h.service.CreateRoom(r.Context(), roomID, uint32(memberCount))
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to ensure room exists on backend",
			Details: map[string]string{"roomID": roomID, "error": err.Error()},
		})
	}

	dbUser, err := h.service.queries.GetUserByID(r.Context(), user.UserID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get user by ID",
			Details: map[string]string{
				"error":   err.Error(),
				"user_id": user.UserID.String(),
			},
		})
		errutil.UnauthorisedResponse(w)
		return
	}

	isAdmin, isMember := h.service.checkMemberPermissions(r.Context(), user, roomID)
	canPublish := true

	token, err := h.service.GenerateToken(TokenParams{
		RoomName:        roomID,
		Identity:        user.UserID,
		ParticipantName: dbUser.Username,
		IsAdmin:         isAdmin,
		Duration:        duration,
		CanPublish:      canPublish,
	})
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to generate secure live meeting access token",
			Details: map[string]string{
				"error":  err.Error(),
				"userID": user.UserID.String(),
				"role":   user.Role,
			},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to generate secure access token", http.StatusInternalServerError)

		return
	}

	if !isMember {
		errutil.UnauthorisedResponse(w)
		return
	}

	props := meetings.RoomProps{
		RoomName:    roomID,
		SubjectName: subject,
		UserName:    dbUser.Username,
		UserRole:    user.Role,
		IsAdmin:     isAdmin,
		CanPublish:  canPublish,
		StartMuted:  !isAdmin,
		LiveKitURL:  h.service.GetURL(),
		Token:       token,
	}

	meetings.RoomView(props).Render(r.Context(), w)
}

func (h *MeetingHandler) PostMute(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	roomID := r.PathValue("roomID")

	isAdmin, _ := h.service.checkMemberPermissions(r.Context(), user, roomID)
	if !ok || !isAdmin {
		errutil.UnauthorisedResponse(w)
		return
	}

	targetID := r.PathValue("participantID")
	mute := r.URL.Query().Get("mute") == "true"

	err := h.service.MuteParticipant(r.Context(), roomID, targetID, mute)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to mute participant",
			Details: map[string]string{"error": err.Error(), "targetID": targetID},
		})

		errutil.BadServerErrResponse(w, "Failed to mute participant")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *MeetingHandler) PostRemove(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	roomID := r.PathValue("roomID")

	isAdmin, _ := h.service.checkMemberPermissions(r.Context(), user, roomID)
	if !ok || !isAdmin {
		errutil.UnauthorisedResponse(w)
		return
	}

	targetID := r.PathValue("participantID")

	err := h.service.RemoveParticipant(r.Context(), roomID, targetID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to remove participant",
			Details: map[string]string{"error": err.Error(), "targetID": targetID},
		})

		errutil.BadServerErrResponse(w, "Failed to remove participant")
		return
	}

	w.WriteHeader(http.StatusOK)

	roomType, idStr, parseOk := ParseRoomID(roomID)
	var entityID uuid.NullUUID
	if parseOk {
		if parsedID, err := uuid.Parse(idStr); err == nil {
			entityID = uuid.NullUUID{UUID: parsedID, Valid: true}
		}
	}

	audit.LogAction(
		h.service.distributor,
		database.MessagingAuditActionTypeParticipantKicked,
		entityID,
		map[string]string{
			"moderator_id":    user.UserID.String(),
			"target_identity": targetID,
			"room_name":       roomID,
			"room_type":       string(roomType),
		},
		r,
		h.service.logger,
	)
}

func (h *MeetingHandler) PostEnd(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	roomID := r.PathValue("roomID")

	isAdmin, _ := h.service.checkMemberPermissions(r.Context(), user, roomID)
	if !ok || !isAdmin {
		errutil.UnauthorisedResponse(w)
		return
	}

	err := h.service.EndRoom(r.Context(), roomID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to delete room on livekit server manually",
			Details: map[string]string{"error": err.Error(), "roomID": roomID},
		})
	}

	_, idStr, ok := ParseRoomID(roomID)
	var duration time.Duration = 0

	if ok {
		if roomUUID, err := uuid.Parse(idStr); err == nil {
			roomData, err := h.service.queries.GetRoom(r.Context(), roomUUID)
			if err == nil {
				duration = time.Since(roomData.CreatedAt)
			}
		}
	}

	h.processRoomCompletion(r.Context(), roomID, duration, user.UserID)

	w.WriteHeader(http.StatusOK)
}

func (h *MeetingHandler) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	authProvider := auth.NewSimpleKeyProvider(
		h.service.config.APIKey,
		h.service.config.APISecret,
	)

	event, err := webhook.ReceiveWebhookEvent(r, authProvider)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "Failed to verify LiveKit webhook signature",
			Details: map[string]string{"error": err.Error()},
		})
		errutil.UnauthorisedResponse(w)
		return
	}

	switch event.Event {
	case "participant_joined":
		h.handleParticipantJoined(event)
	case "participant_left":
		h.handleParticipantLeft(event)
	}
	// case "room_finished":
	// 	h.handleRoomFinished(event)
	// }

	w.WriteHeader(http.StatusOK)
}

func (h *MeetingHandler) handleParticipantJoined(event *livekit.WebhookEvent) {
	errutil.LogInfo(h.service.logger, errutil.LogDetails{
		Message: "participant joined room",
		Details: map[string]string{
			"room":        event.Room.Name,
			"participant": event.Participant.Identity,
		},
	})
}

func (h *MeetingHandler) handleParticipantLeft(event *livekit.WebhookEvent) {
	errutil.LogInfo(h.service.logger, errutil.LogDetails{
		Message: "participant left room",
		Details: map[string]string{
			"room":        event.Room.Name,
			"participant": event.Participant.Identity,
		},
	})
}

func (h *MeetingHandler) handleRoomFinished(event *livekit.WebhookEvent) {
	startTime := time.Unix(event.Room.CreationTime, 0)
	endTime := time.Unix(event.CreatedAt, 0)
	duration := endTime.Sub(startTime)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h.processRoomCompletion(ctx, event.Room.Name, duration, uuid.Nil)
}

func (h *MeetingHandler) processRoomCompletion(ctx context.Context, roomName string, duration time.Duration, actorID uuid.UUID) {
	roomType, idStr, ok := ParseRoomID(roomName)
	if !ok {
		errutil.LogWarn(h.service.logger, errutil.LogDetails{
			Message: "received untyped room ID for completion",
			Details: map[string]string{"roomName": roomName},
		})
		return
	}

	var entityID uuid.NullUUID
	parsedID, err := uuid.Parse(idStr)
	if err == nil {
		entityID = uuid.NullUUID{UUID: parsedID, Valid: true}
	}

	actionType := database.MessagingAuditActionTypeSessionFinished

	switch roomType {
	case RoomTypeBooking:
		actionType = database.MessagingAuditActionTypeBookingCompleted
		if entityID.Valid {
			tutorID, err := finutils.CompleteBookingFinancials(ctx, h.service.db, h.service.queries, entityID.UUID, h.service.logger)
			if err != nil {
				errutil.LogError(h.service.logger, errutil.LogDetails{
					Message: "critical: failed to finalize booking financials after room completion",
					Details: map[string]string{"booking_id": entityID.UUID.String(), "error": err.Error()},
				})
			}

			if actorID == uuid.Nil && tutorID != uuid.Nil {
				actorID = tutorID
			}
		}
	case RoomTypeGroupClass:
		actionType = database.MessagingAuditActionTypeSessionFinished
		if entityID.Valid {
			_, err := h.service.queries.MarkGroupSessionCompleted(ctx, entityID.UUID)
			if err != nil {
				errutil.LogError(h.service.logger, errutil.LogDetails{
					Message: "failed to mark group class session as completed",
					Details: map[string]string{"session_id": entityID.UUID.String(), "error": err.Error()},
				})
			}

			if actorID == uuid.Nil {
				sessionData, err := h.service.queries.GetGroupSessionByID(ctx, entityID.UUID)
				if err == nil {
					actorID = sessionData.TutorID
				} else {
					errutil.LogError(h.service.logger, errutil.LogDetails{
						Message: "failed to fetch group session for audit log actor attribution",
						Details: map[string]string{"session_id": entityID.UUID.String(), "error": err.Error()},
					})
				}
			}
		}
	case RoomTypeDispute:
		// TODO: implement dispute resolution notification
	}

	details := map[string]string{
		"room_type": string(roomType),
		"room_name": roomName,
		"duration":  duration.String(),
		"minutes":   fmt.Sprintf("%d", int(duration.Minutes())),
	}

	detailsJSON, _ := json.Marshal(details)
	_, err = h.service.queries.CreateAuditLog(ctx, database.CreateAuditLogParams{
		ActorID:    uuid.NullUUID{UUID: actorID, Valid: actorID != uuid.Nil},
		ActionType: actionType,
		TargetID:   entityID,
		Details:    pqtype.NullRawMessage{RawMessage: detailsJSON, Valid: true},
		IpAddress:  sql.NullString{Valid: false},
	})
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to create audit log",
			Details: map[string]string{"error": err.Error()},
		})
	}

	err = h.service.queries.SoftDeleteRoom(ctx, database.SoftDeleteRoomParams{
		RoomID:    parsedID,
		ExpiresAt: sql.NullTime{Time: time.Now().Add(30 * time.Minute), Valid: true},
	})
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to soft delete room",
			Details: map[string]string{"error": err.Error()},
		})
	}
}
