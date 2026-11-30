package meetings

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

type MeetingConfig struct {
	APIKey     string
	APISecret  string
	LiveKitURL string
}

type MeetingService struct {
	config          MeetingConfig
	roomClient      *lksdk.RoomServiceClient
	maxDuration     time.Duration
	maxParticipants uint32
	sessionManager  *scs.SessionManager
	db              *sql.DB
	queries         *database.Queries
	logger          *slog.Logger
	distributor     worker.Distributor
}

func NewMeetingService(cfg MeetingConfig, maxDuration time.Duration, maxParticipants uint32, conn *sql.DB, q *database.Queries, logger *slog.Logger, sessionManager *scs.SessionManager, dist worker.Distributor) *MeetingService {
	client := lksdk.NewRoomServiceClient(cfg.LiveKitURL, cfg.APIKey, cfg.APISecret)

	return &MeetingService{
		config:          cfg,
		roomClient:      client,
		db:              conn,
		queries:         q,
		logger:          logger,
		maxDuration:     maxDuration,
		maxParticipants: maxParticipants,
		sessionManager:  sessionManager,
		distributor:     dist,
	}
}

// TokenParams defines the required claims to enter a LiveKit room
type TokenParams struct {
	RoomName        string
	Identity        uuid.UUID
	ParticipantName string
	IsAdmin         bool
	CanPublish      bool
	Duration        time.Duration
}

// GenerateToken creates a cryptographically signed JWT for the frontend
func (s *MeetingService) GenerateToken(params TokenParams) (string, error) {
	if params.Duration == 0 {
		params.Duration = 2 * time.Hour
	}

	at := auth.NewAccessToken(s.config.APIKey, s.config.APISecret)

	canPublish := params.CanPublish
	canPublishData := true

	grant := &auth.VideoGrant{
		RoomJoin:       true,
		Room:           params.RoomName,
		RoomAdmin:      params.IsAdmin,
		CanPublish:     &canPublish,
		CanPublishData: &canPublishData,
	}

	at.SetVideoGrant(grant).
		SetIdentity(params.Identity.String()).
		SetName(params.ParticipantName).
		SetValidFor(params.Duration)

	return at.ToJWT()
}

func (s *MeetingService) GetURL() string {
	return s.config.LiveKitURL
}

// CreateRoom initializes a room on the LiveKit server
func (s *MeetingService) CreateRoom(ctx context.Context, roomName string, numOfMembers uint32) error {
	maxParticipants := s.maxParticipants
	if numOfMembers != 0 && numOfMembers <= s.maxParticipants {
		maxParticipants = numOfMembers
	}
	_, err := s.roomClient.CreateRoom(ctx, &livekit.CreateRoomRequest{
		Name:            roomName,
		EmptyTimeout:    300,
		MaxParticipants: maxParticipants,
	})
	return err
}

// ValidateRoomCheck ensures the room isn't over capacity or historically closed
func (s *MeetingService) ValidateRoomCheck(ctx context.Context, roomName string, maxParticipants int) (bool, string) {
	rooms, err := s.roomClient.ListRooms(ctx, &livekit.ListRoomsRequest{Names: []string{roomName}})
	if err != nil || len(rooms.Rooms) == 0 {
		return true, ""
	}

	activeRoom := rooms.Rooms[0]
	if int(activeRoom.NumParticipants) >= maxParticipants {
		return false, "This room is currently at maximum capacity."
	}

	roomAge := time.Since(time.Unix(activeRoom.CreationTime, 0))
	if roomAge > s.maxDuration {
		return false, "This meeting session has expired."
	}

	return true, ""
}

// MuteParticipant mutes all audio tracks published by a specific participant
func (s *MeetingService) MuteParticipant(ctx context.Context, roomName, identity string, mute bool) error {
	p, err := s.roomClient.GetParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
	if err != nil {
		return err
	}

	for _, track := range p.Tracks {
		if track.Type == livekit.TrackType_AUDIO {
			_, err = s.roomClient.MutePublishedTrack(ctx, &livekit.MuteRoomTrackRequest{
				Room:     roomName,
				Identity: identity,
				TrackSid: track.Sid,
				Muted:    mute,
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// RemoveParticipant forcefully disconnects a user from the room
func (s *MeetingService) RemoveParticipant(ctx context.Context, roomName, identity string) error {
	_, err := s.roomClient.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
	return err
}

// EndRoom forcefully terminates an active room on the LiveKit server.
// This will immediately disconnect all active participants.
func (s *MeetingService) EndRoom(ctx context.Context, roomName string) error {
	_, err := s.roomClient.DeleteRoom(ctx, &livekit.DeleteRoomRequest{
		Room: roomName,
	})
	return err
}

// checkMemberPermissions a helper to verify room participants room specific role/permissions.
func (s *MeetingService) checkMemberPermissions(ctx context.Context, user securityutils.User, roomID string) (isAdmin, isMember bool) {
	if user.Role == string(database.IdentityUserRoleAdmin) || user.Role == string(database.IdentityUserRoleSupport) {
		return true, true
	}

	roomType, idStr, ok := ParseRoomID(roomID)
	if !ok {
		return false, false
	}

	roomUUID, err := uuid.Parse(idStr)
	if err != nil {
		errutil.LogWarn(s.logger, errutil.LogDetails{
			Message: "failed to parse booking ID from room string",
			Details: map[string]string{
				"idStr":  idStr,
				"userID": user.UserID.String(),
			},
		})

		return false, false
	}

	if user.Role == string(database.IdentityUserRoleTutor) {
		switch roomType {
		case RoomTypeBooking:
			isAdmin, err = s.queries.IsUserTutorForBooking(ctx, database.IsUserTutorForBookingParams{
				BookingID: roomUUID,
				TutorID:   user.UserID,
			})
			if err != nil {
				errutil.LogError(s.logger, errutil.LogDetails{
					Message: "failed to verify tutor ownership for booking room",
					Details: map[string]string{
						"error":     err.Error(),
						"tutorID":   user.UserID.String(),
						"bookingID": roomUUID.String(),
					},
				})

				return false, false
			}
		case RoomTypeGroupClass:
			isAdmin, err = s.queries.IsUserTutorForGroupSession(ctx, database.IsUserTutorForGroupSessionParams{
				SessionID: roomUUID,
				TutorID:   user.UserID,
			})
			if err != nil {
				errutil.LogError(s.logger, errutil.LogDetails{
					Message: "failed to verify tutor ownership for group class room",
					Details: map[string]string{
						"error":     err.Error(),
						"tutorID":   user.UserID.String(),
						"sessionID": roomUUID.String(),
					},
				})
				return false, false
			}
		}
	}

	isMember, err = s.queries.CheckRoomMembership(ctx, database.CheckRoomMembershipParams{
		RoomID: roomUUID,
		UserID: user.UserID,
	})
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to check room membership",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		isMember = false
	}

	return isAdmin, isMember
}

// GetActiveRooms queries the LiveKit server for all currently active rooms
func (s *MeetingService) GetActiveRooms(ctx context.Context) ([]*livekit.Room, error) {
	res, err := s.roomClient.ListRooms(ctx, &livekit.ListRoomsRequest{})
	if err != nil {
		return nil, err
	}
	return res.Rooms, nil
}

func (s *MeetingService) GetRoomByName(ctx context.Context, name string) (*livekit.Room, error) {
	rooms, err := s.roomClient.ListRooms(ctx, &livekit.ListRoomsRequest{Names: []string{name}})
	if err != nil {
		return nil, err
	} else if len(rooms.Rooms) == 0 {
		return nil, errors.New("room not found")
	}

	return rooms.Rooms[0], nil
}

// GetRoomParticipants fetches the users currently inside a specific room
func (s *MeetingService) GetRoomParticipants(ctx context.Context, roomName string) ([]*livekit.ParticipantInfo, error) {
	res, err := s.roomClient.ListParticipants(ctx, &livekit.ListParticipantsRequest{
		Room: roomName,
	})
	if err != nil {
		return nil, err
	}
	return res.Participants, nil
}
