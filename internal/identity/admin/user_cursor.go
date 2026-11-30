package admin

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// encodeUserCursor: base64(LastName|FirstName|UUID)
func encodeUserCursor(last, first, id string) string {
	raw := fmt.Sprintf("%s|%s|%s", last, first, id)
	return base64.URLEncoding.EncodeToString([]byte(raw))
}

func decodeUserCursor(encoded string) (last, first, id string, ok bool) {
	if encoded == "" {
		return "", "", "", false
	}
	decoded, err := base64.URLEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", "", false
	}
	parts := strings.Split(string(decoded), "|")
	if len(parts) != 3 {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}
