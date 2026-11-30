package meetings

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"

	"qlikrasen/internal/pkg/assert"
	"qlikrasen/internal/pkg/require"
)

func setupMockLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRoomIDHelpers(t *testing.T) {
	t.Run("Format and Parse Booking ID", func(t *testing.T) {
		id := uuid.New().String()
		roomStr := FormatRoomID(RoomTypeBooking, id)

		assert.Equal(t, "booking:"+id, roomStr)

		rType, parsedID, ok := ParseRoomID(roomStr)
		assert.True(t, ok)
		assert.Equal(t, RoomTypeBooking, rType)
		assert.Equal(t, id, parsedID)
	})

	t.Run("Invalid Format", func(t *testing.T) {
		_, _, ok := ParseRoomID("invalid-format-without-colon")
		assert.False(t, ok)
	})
}

func TestGenerateToken(t *testing.T) {
	cfg := MeetingConfig{APIKey: "test-key", APISecret: "test-secret"}
	svc := NewMeetingService(cfg, 2*time.Hour, 10, nil, nil, setupMockLogger(), nil, nil)

	userID := uuid.New()
	params := TokenParams{
		RoomName:        "booking:123",
		Identity:        userID,
		ParticipantName: "Test Tutor",
		IsAdmin:         true,
		CanPublish:      true,
		Duration:        time.Hour,
	}

	token, err := svc.GenerateToken(params)
	require.NoError(t, err)
	assert.NotEmpty(t, token)

	parts := strings.Split(token, ".")
	require.Equal(t, 3, len(parts), "Expected a valid JWT with 3 parts")

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err, "Failed to base64 decode JWT payload")

	var claims struct {
		Name  string           `json:"name"`
		Sub   string           `json:"sub"`
		Video *auth.VideoGrant `json:"video"`
	}

	err = json.Unmarshal(payloadBytes, &claims)
	require.NoError(t, err, "Failed to unmarshal JWT payload")

	assert.Equal(t, "Test Tutor", claims.Name)
	assert.Equal(t, userID.String(), claims.Sub)

	assert.NotNil(t, claims.Video)
	assert.True(t, claims.Video.RoomJoin)
	assert.Equal(t, "booking:123", claims.Video.Room)
	assert.True(t, claims.Video.RoomAdmin)
	assert.NotNil(t, claims.Video.CanPublish)
	assert.True(t, *claims.Video.CanPublish)
}

func TestLiveKitServiceOperations(t *testing.T) {
	livekitMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/protobuf")

		var msg proto.Message

		switch r.URL.Path {
		case "/twirp/livekit.RoomService/CreateRoom":
			msg = &livekit.Room{Name: "booking:123", EmptyTimeout: 300, MaxParticipants: 2}

		case "/twirp/livekit.RoomService/ListRooms":
			msg = &livekit.ListRoomsResponse{
				Rooms: []*livekit.Room{
					{Name: "booking:123", NumParticipants: 1, CreationTime: time.Now().Unix()},
				},
			}

		case "/twirp/livekit.RoomService/GetParticipant":
			msg = &livekit.ParticipantInfo{
				Identity: "user-123",
				Tracks: []*livekit.TrackInfo{
					{Sid: "track_audio_1", Type: livekit.TrackType_AUDIO},
				},
			}

		case "/twirp/livekit.RoomService/MutePublishedTrack":
			msg = &livekit.MuteRoomTrackResponse{
				Track: &livekit.TrackInfo{Sid: "track_audio_1", Muted: true},
			}

		case "/twirp/livekit.RoomService/RemoveParticipant":
			msg = &livekit.RemoveParticipantResponse{}

		case "/twirp/livekit.RoomService/DeleteRoom":
			msg = &livekit.DeleteRoomResponse{}

		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}

		b, err := proto.Marshal(msg)
		if err == nil {
			w.Write(b)
		}
	}))
	defer livekitMock.Close()

	cfg := MeetingConfig{
		APIKey:     "key",
		APISecret:  "secret",
		LiveKitURL: livekitMock.URL,
	}

	svc := NewMeetingService(cfg, 2*time.Hour, 10, nil, nil, setupMockLogger(), nil, nil)
	ctx := context.Background()

	t.Run("CreateRoom", func(t *testing.T) {
		err := svc.CreateRoom(ctx, "booking:123", 2)
		require.NoError(t, err)
	})

	t.Run("ValidateRoomCheck - Under Capacity", func(t *testing.T) {
		valid, reason := svc.ValidateRoomCheck(ctx, "booking:123", 10)
		assert.True(t, valid)
		assert.Empty(t, reason)
	})

	t.Run("MuteParticipant", func(t *testing.T) {
		err := svc.MuteParticipant(ctx, "booking:123", "user-123", true)
		require.NoError(t, err)
	})

	t.Run("RemoveParticipant", func(t *testing.T) {
		err := svc.RemoveParticipant(ctx, "booking:123", "user-123")
		require.NoError(t, err)
	})

	t.Run("EndRoom", func(t *testing.T) {
		err := svc.EndRoom(ctx, "booking:123")
		require.NoError(t, err)
	})
}
