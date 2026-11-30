package timeutil

import (
	"fmt"
	"time"
)

type UrgencyLevel string

const (
	UrgencyCritical UrgencyLevel = "critical" // < 24h
	UrgencyHigh     UrgencyLevel = "high"     // < 48h
	UrgencyNormal   UrgencyLevel = "normal"   // > 48h
	UrgencyExpired  UrgencyLevel = "expired"
)

func GetUrgency(dueDate time.Time) (string, UrgencyLevel) {
	remaining := time.Until(dueDate)

	if remaining <= 0 {
		return "Expired", UrgencyExpired
	}

	days := int(remaining.Hours() / 24)
	hours := int(remaining.Hours()) % 24

	var level UrgencyLevel
	switch {
	case remaining.Hours() < 24:
		level = UrgencyCritical
	case remaining.Hours() < 48:
		level = UrgencyHigh
	default:
		level = UrgencyNormal
	}

	if days > 0 {
		return fmt.Sprintf("%dd %dh remaining", days, hours), level
	}
	return fmt.Sprintf("%dh remaining", hours), level
}

// AppTimeZone returns central african time zone format
func AppTimeZone(value time.Time) time.Time {
	mwZone := time.FixedZone("CAT", 2*60*60)

	return value.In(mwZone)
}

// FormatToUserTimezone takes a UTC database timestamp and formats it
// according to the user's stored IANA timezone (e.g., "Africa/Blantyre").
// Returns a string representation of the timestamp.
func FormatToUserTimezone(dbTime time.Time, userTimezone string, layout string) string {
	return ToUserTimezone(dbTime, userTimezone).Format(layout)
}

// ToUserTimezone formats time to user timezone and returns time value
func ToUserTimezone(timeToFormat time.Time, tz string) time.Time {
	if tz == "" {
		return timeToFormat.UTC()
	}

	loc, err := time.LoadLocation(tz)
	if err != nil {
		return timeToFormat.UTC()
	}

	return timeToFormat.In(loc)
}

// ConvertWeeklySchedule translates a recurring weekly schedule (day + time)
// from a source timezone to a target timezone.
// It uses a modern reference date to avoid Year 0001 Local Mean Time (LMT) offsets.
func ConvertWeeklySchedule(dayOfWeek int32, scheduleTime time.Time, sourceTimezone string, targetTimezone string) (string, string) {
	sourceLoc, err := time.LoadLocation(sourceTimezone)
	if err != nil {
		sourceLoc = time.UTC
	}

	baseSunday := time.Date(2023, 1, 1, 0, 0, 0, 0, sourceLoc)

	sourceTimeLocal := time.Date(
		baseSunday.Year(), baseSunday.Month(), baseSunday.Day()+int(dayOfWeek),
		scheduleTime.Hour(), scheduleTime.Minute(), 0, 0, sourceLoc,
	)

	targetLoc, err := time.LoadLocation(targetTimezone)
	if err != nil {
		targetLoc = time.UTC
	}

	targetTime := sourceTimeLocal.In(targetLoc)

	return targetTime.Weekday().String(), targetTime.Format("15:04")
}
