package timeutil

import (
	"testing"
	"time"

	_ "time/tzdata"
)

func TestGetUrgency(t *testing.T) {
	now := time.Now()

	buffer := 2 * time.Minute

	tests := []struct {
		name      string
		dueDate   time.Time
		wantText  string
		wantLevel UrgencyLevel
	}{
		{
			name:      "Expired - Past time",
			dueDate:   now.Add(-1 * time.Hour),
			wantText:  "Expired",
			wantLevel: UrgencyExpired,
		},
		{
			name:      "Expired - Exact now",
			dueDate:   now,
			wantText:  "Expired",
			wantLevel: UrgencyExpired,
		},
		{
			name:      "Critical - Hours only (< 24h)",
			dueDate:   now.Add(15*time.Hour + buffer),
			wantText:  "15h remaining",
			wantLevel: UrgencyCritical,
		},
		{
			name:      "Critical - Edge of high (23h)",
			dueDate:   now.Add(23*time.Hour + buffer),
			wantText:  "23h remaining",
			wantLevel: UrgencyCritical,
		},
		{
			name:      "High - Exactly 1 day and some hours (25h)",
			dueDate:   now.Add(25*time.Hour + buffer),
			wantText:  "1d 1h remaining",
			wantLevel: UrgencyHigh,
		},
		{
			name:      "High - Upper limit of high (47h)",
			dueDate:   now.Add(47*time.Hour + buffer),
			wantText:  "1d 23h remaining",
			wantLevel: UrgencyHigh,
		},
		{
			name:      "Normal - Edge case just over 48h (49h)",
			dueDate:   now.Add(49*time.Hour + buffer),
			wantText:  "2d 1h remaining",
			wantLevel: UrgencyNormal,
		},
		{
			name:      "Normal - Far future (100h)",
			dueDate:   now.Add(100*time.Hour + buffer),
			wantText:  "4d 4h remaining",
			wantLevel: UrgencyNormal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotText, gotLevel := GetUrgency(tt.dueDate)

			if gotText != tt.wantText {
				t.Errorf("GetUrgency() text = %v, want %v", gotText, tt.wantText)
			}
			if gotLevel != tt.wantLevel {
				t.Errorf("GetUrgency() level = %v, want %v", gotLevel, tt.wantLevel)
			}
		})
	}
}

func TestAppTimeZone(t *testing.T) {
	inputTime := time.Date(2023, 1, 1, 12, 0, 0, 0, time.UTC)

	got := AppTimeZone(inputTime)

	name, offset := got.Zone()

	if name != "CAT" {
		t.Errorf("AppTimeZone() zone name = %v, want CAT", name)
	}

	if offset != 7200 {
		t.Errorf("AppTimeZone() offset = %v, want 7200", offset)
	}

	if !got.Equal(inputTime) {
		t.Errorf("AppTimeZone() absolute time changed, got %v, want %v", got, inputTime)
	}
}

func TestFormatToUserTimezone(t *testing.T) {
	layout := time.RFC3339
	customLayout := "2006-01-02 15:04"

	baseUTC := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

	winterUTC := time.Date(2026, 1, 16, 12, 0, 0, 0, time.UTC)

	tokyoLoc := time.FixedZone("JST", 9*60*60)
	tokyoTime := time.Date(2026, 9, 16, 21, 0, 0, 0, tokyoLoc)

	tests := []struct {
		name         string
		dbTime       time.Time
		userTimezone string
		layout       string
		want         string
	}{
		{
			name:         "Valid timezone: Positive offset (Africa/Blantyre UTC+2)",
			dbTime:       baseUTC,
			userTimezone: "Africa/Blantyre",
			layout:       layout,
			want:         "2026-09-16T14:00:00+02:00",
		},
		{
			name:         "Valid timezone: Negative offset with DST (America/New_York in Sept, EDT UTC-4)",
			dbTime:       baseUTC,
			userTimezone: "America/New_York",
			layout:       layout,
			want:         "2026-09-16T08:00:00-04:00",
		},
		{
			name:         "Valid timezone: Negative offset without DST (America/New_York in Jan, EST UTC-5)",
			dbTime:       winterUTC,
			userTimezone: "America/New_York",
			layout:       layout,
			want:         "2026-01-16T07:00:00-05:00",
		},
		{
			name:         "Empty timezone string falls back to UTC",
			dbTime:       baseUTC,
			userTimezone: "",
			layout:       layout,
			want:         "2026-09-16T12:00:00Z",
		},
		{
			name:         "Invalid timezone string falls back to UTC",
			dbTime:       baseUTC,
			userTimezone: "Invalid/Location_String",
			layout:       layout,
			want:         "2026-09-16T12:00:00Z",
		},
		{
			name:         "Input time not in UTC successfully converts to target timezone",
			dbTime:       tokyoTime,
			userTimezone: "Europe/London",
			layout:       layout,
			want:         "2026-09-16T13:00:00+01:00",
		},
		{
			name:         "Custom formatting layout",
			dbTime:       baseUTC,
			userTimezone: "Asia/Tokyo",
			layout:       customLayout,
			want:         "2026-09-16 21:00",
		},
		{
			name:         "Zero value time with invalid timezone",
			dbTime:       time.Time{},
			userTimezone: "Invalid_TZ",
			layout:       layout,
			want:         "0001-01-01T00:00:00Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatToUserTimezone(tt.dbTime, tt.userTimezone, tt.layout)
			if got != tt.want {
				t.Errorf("FormatToUserTimezone() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestToUserTimezone(t *testing.T) {
	baseUTC := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		timeToFormat time.Time
		tz           string
		wantHour     int
	}{
		{
			name:         "Africa/Blantyre (UTC+2)",
			timeToFormat: baseUTC,
			tz:           "Africa/Blantyre",
			wantHour:     14,
		},
		{
			name:         "America/New_York (UTC-4 in Sept)",
			timeToFormat: baseUTC,
			tz:           "America/New_York",
			wantHour:     8,
		},
		{
			name:         "Fallback to UTC on empty timezone",
			timeToFormat: baseUTC,
			tz:           "",
			wantHour:     12,
		},
		{
			name:         "Fallback to original time on invalid timezone",
			timeToFormat: baseUTC,
			tz:           "Invalid/Zone",
			wantHour:     12,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ToUserTimezone(tt.timeToFormat, tt.tz)

			if !got.Equal(tt.timeToFormat) {
				t.Errorf("ToUserTimezone() changed absolute time: got %v, want %v", got, tt.timeToFormat)
			}

			if got.Hour() != tt.wantHour {
				t.Errorf("ToUserTimezone() hour = %v, want %v", got.Hour(), tt.wantHour)
			}
		})
	}
}

func TestConvertWeeklySchedule(t *testing.T) {
	makeTime := func(hour, minute int) time.Time {
		return time.Date(0, 1, 1, hour, minute, 0, 0, time.UTC)
	}

	tests := []struct {
		name           string
		dayOfWeek      int32
		scheduleTime   time.Time
		sourceTimezone string
		targetTimezone string
		wantDay        string
		wantTime       string
	}{
		{
			name:           "Same timezone, no change",
			dayOfWeek:      1,
			scheduleTime:   makeTime(14, 30),
			sourceTimezone: "Africa/Blantyre",
			targetTimezone: "Africa/Blantyre",
			wantDay:        "Monday",
			wantTime:       "14:30",
		},
		{
			name:           "Forward Day Rollover (Late NY to Early London)",
			dayOfWeek:      2,
			scheduleTime:   makeTime(23, 0),
			sourceTimezone: "America/New_York",
			targetTimezone: "Europe/London",
			wantDay:        "Wednesday",
			wantTime:       "04:00",
		},
		{
			name:           "Backward Day Rollover (Early London to Late NY)",
			dayOfWeek:      1,
			scheduleTime:   makeTime(2, 0),
			sourceTimezone: "Europe/London",
			targetTimezone: "America/New_York",
			wantDay:        "Sunday",
			wantTime:       "21:00",
		},
		{
			name:           "Half-hour timezone offset (UTC to India)",
			dayOfWeek:      5,
			scheduleTime:   makeTime(12, 0),
			sourceTimezone: "UTC",
			targetTimezone: "Asia/Kolkata",
			wantDay:        "Friday",
			wantTime:       "17:30",
		},
		{
			name:           "Invalid source timezone falls back to UTC",
			dayOfWeek:      3,
			scheduleTime:   makeTime(12, 0),
			sourceTimezone: "Invalid/Zone",
			targetTimezone: "Africa/Blantyre",
			wantDay:        "Wednesday",
			wantTime:       "14:00",
		},
		{
			name:           "Invalid target timezone falls back to UTC",
			dayOfWeek:      4,
			scheduleTime:   makeTime(12, 0),
			sourceTimezone: "Africa/Blantyre",
			targetTimezone: "Invalid/Zone",
			wantDay:        "Thursday",
			wantTime:       "10:00",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotDay, gotTime := ConvertWeeklySchedule(tt.dayOfWeek, tt.scheduleTime, tt.sourceTimezone, tt.targetTimezone)

			if gotDay != tt.wantDay {
				t.Errorf("ConvertWeeklySchedule() gotDay = %v, want %v", gotDay, tt.wantDay)
			}
			if gotTime != tt.wantTime {
				t.Errorf("ConvertWeeklySchedule() gotTime = %v, want %v", gotTime, tt.wantTime)
			}
		})
	}
}
