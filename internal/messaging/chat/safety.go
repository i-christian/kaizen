package chat

import (
	"regexp"

	"qlikrasen/internal/pkg/moderation"
	"qlikrasen/internal/pkg/stringutil"
)

var (
	emailRegex = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	phoneRegex = regexp.MustCompile(`(?:\+?\d{1,3}[-.\s]?)?(?:\(?\d{3}\)?[-.\s]?)?\d{3}[-.\s]?\d{4}`)
)

// redactContactInfo sanitizes chat messages to prevent contact sharing.
func redactContactInfo(message string) string {
	redacted := emailRegex.ReplaceAllString(message, "[EMAIL REDACTED]")
	redacted = phoneRegex.ReplaceAllString(redacted, "[PHONE REDACTED]")
	return redacted
}

// MessageProcessor handles the safety lifecycle of a chat message.
type MessageProcessor struct {
	filter *moderation.ProfanityFilter
}

func NewMessageProcessor() *MessageProcessor {
	return &MessageProcessor{
		filter: moderation.NewProfanityFilter(),
	}
}

// PrepareMessage cleans the string for database storage and broadcast.
func (mp *MessageProcessor) PrepareMessage(input string) (string, bool) {
	clean := stringutil.SanitizePlain(input)

	if mp.filter.ContainsProfanity(clean) {
		censored := mp.filter.Censor(clean)
		return censored, true
	}

	return clean, false
}
