package meetings

import (
	"fmt"
	"strings"
)

type RoomType string

const (
	RoomTypeBooking    RoomType = "booking"
	RoomTypeGroupClass RoomType = "group_class"
	RoomTypeDispute    RoomType = "dispute"
	RoomTypeSupport    RoomType = "support"
	RoomTypeGeneric    RoomType = "generic"
)

// FormatRoomID ensures we always use the same separator and format
func FormatRoomID(t RoomType, id string) string {
	return fmt.Sprintf("%s:%s", t, id)
}

// ParseRoomID splits the room string safely
func ParseRoomID(roomID string) (RoomType, string, bool) {
	prefix, id, found := strings.Cut(roomID, ":")
	if !found {
		return "", roomID, false
	}
	return RoomType(prefix), id, true
}
