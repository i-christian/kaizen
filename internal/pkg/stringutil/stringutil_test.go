package stringutil

import (
	"os"
	"strconv"
	"testing"
	"time"

	"qlikrasen/internal/pkg/assert"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
)

func TestCapitaliseString(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"john doe", "John Doe"},
		{"JANE DOE", "Jane Doe"},
		{"apple", "Apple"},
		{"", ""},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.expected, CapitaliseString(tt.input))
	}
}

func TestHumaniseWord(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"test_string", "test string"},
		{"double_test_string", "double test string"},
		{"nothing to change", "nothing to change"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			assert.Equal(t, tt.expected, HumaniseWord(tt.input))
		})
	}
}

func TestNormalizePhone(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"0888123456", "888123456"},
		{"+265 888 123 456", "888123456"},
		{"888123456", "888123456"},
		{"123", "123"},
		{"01234567890123", "567890123"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			assert.Equal(t, tt.expected, NormalizePhone(tt.input))
		})
	}
}

func TestFloatConversions(t *testing.T) {
	t.Run("ConvertStringToFloat", func(t *testing.T) {
		val, err := ConvertStringToFloat("12.35")
		assert.NoError(t, err)
		assert.Equal(t, 12.35, val)

		_, err = ConvertStringToFloat("invalid")
		assert.Error(t, err)
	})

	t.Run("ConvertFloatToString", func(t *testing.T) {
		assert.Equal(t, "12.35", ConvertFloatToString(12.345))
		assert.Equal(t, "12.00", ConvertFloatToString(12.0))
	})
}

func TestNormaliseCurrency(t *testing.T) {
	assert.Equal(t, money.USD, NormaliseCurrency("usd"))
	assert.Equal(t, money.USD, NormaliseCurrency("USD"))
	assert.Equal(t, money.MWK, NormaliseCurrency("mwk"))
	assert.Equal(t, money.MWK, NormaliseCurrency("EUR"))
}

func TestMoneyFormatting(t *testing.T) {
	t.Run("ToMoney with currency", func(t *testing.T) {
		m := ToMoney("1500.50", money.USD)
		assert.Equal(t, int64(150050), m.Amount())
		assert.Equal(t, money.USD, m.Currency().Code)
	})

	t.Run("FormatMoney with currency", func(t *testing.T) {
		display := FormatMoney("1500.50", money.USD)
		assert.Contains(t, display, "$1,500.50")
	})
}

func TestDateAndTimeGenerators(t *testing.T) {
	t.Run("DaysOfWeek", func(t *testing.T) {
		days := DaysOfWeek()
		assert.Len(t, days, 7)
		assert.Equal(t, "Sunday", days[0])
		assert.Equal(t, "Saturday", days[6])
	})

	t.Run("ShortDaysOfWeek", func(t *testing.T) {
		days := ShortDaysOfWeek()
		assert.Len(t, days, 7)
		assert.Equal(t, "S", days[0])
	})

	t.Run("GetDayName", func(t *testing.T) {
		assert.Equal(t, "Sun", GetDayName("0"))
		assert.Equal(t, "Sat", GetDayName("6"))
		assert.Equal(t, "", GetDayName("7"))
		assert.Equal(t, "", GetDayName("invalid"))
		assert.Equal(t, "", GetDayName(""))
	})
}

func TestFormatBytes(t *testing.T) {
	assert.Equal(t, "500 B", FormatBytes(500))
	assert.Equal(t, "1.0 KiB", FormatBytes(1024))
	assert.Equal(t, "1.5 KiB", FormatBytes(1536))
	assert.Equal(t, "1.0 MiB", FormatBytes(1048576))
}

func TestGetCategoryName(t *testing.T) {
	assert.Equal(t, "Programming", GetCategoryName("programming"))
	assert.Equal(t, "", GetCategoryName(""))
}

func TestTimeFormatting(t *testing.T) {
	t.Run("ParseTime", func(t *testing.T) {
		parsed, err := ParseTime("14:30")
		assert.NoError(t, err)
		assert.Equal(t, 14, parsed.Hour())
		assert.Equal(t, 30, parsed.Minute())

		_, err = ParseTime("invalid")
		assert.Error(t, err)
	})

	t.Run("FormatTime", func(t *testing.T) {
		tm := time.Date(0, 1, 1, 14, 30, 0, 0, time.UTC)
		assert.Equal(t, "14:30", FormatTime(tm))
	})

	t.Run("DateString", func(t *testing.T) {
		tm := time.Date(2023, time.October, 15, 0, 0, 0, 0, time.UTC)
		assert.Equal(t, "Oct 15, 2023", DateString(tm))
	})
}

func TestFormatChatTime(t *testing.T) {
	now := time.Now()

	today := time.Date(now.Year(), now.Month(), now.Day(), 14, 30, 0, 0, now.Location())
	assert.Equal(t, "14:30", FormatChatTime(today))

	earlierThisYear := time.Date(now.Year(), time.January, 1, 9, 15, 0, 0, now.Location())

	if now.Month() != time.January || now.Day() != 1 {
		assert.Equal(t, "Jan 01, 09:15", FormatChatTime(earlierThisYear))
	}

	lastYear := time.Date(now.Year()-1, time.December, 25, 18, 0, 0, 0, now.Location())
	assert.Equal(t, "Dec 25 "+strconv.Itoa(now.Year()-1)+", 18:00", FormatChatTime(lastYear))

	assert.Equal(t, "", FormatChatTime(time.Time{}))
}

func TestFormatValue(t *testing.T) {
	assert.Equal(t, "123", FormatValue(123))
	assert.Equal(t, "hello", FormatValue("hello"))
	assert.Equal(t, "", FormatValue(nil))
}

func TestIntegerConversions(t *testing.T) {
	t.Run("ConvertStringToInt", func(t *testing.T) {
		val, err := ConvertStringToInt(" 42 ")
		assert.NoError(t, err)
		assert.Equal(t, 42, val)

		_, err = ConvertStringToInt("abc")
		assert.Error(t, err)
	})

	t.Run("ConvertStringToInt64", func(t *testing.T) {
		val, err := ConvertStringToInt64(" 1234567890 ")
		assert.NoError(t, err)
		assert.Equal(t, int64(1234567890), val)
	})

	t.Run("ConvertIntToString", func(t *testing.T) {
		assert.Equal(t, "42", ConvertIntToString(42))
	})

	t.Run("ConvertToPercentage", func(t *testing.T) {
		assert.Equal(t, 75.0, ConvertToPercentage("0.75"))
		assert.Equal(t, 0.0, ConvertToPercentage("invalid"))
	})
}

func TestShowIf(t *testing.T) {
	assert.Equal(t, "active", ShowIf(true, "active"))
	assert.Equal(t, "", ShowIf(false, "active"))
}

func TestUUIDv7Helpers(t *testing.T) {
	t.Run("NewUUIDv7 and ExtractTime", func(t *testing.T) {
		id, generatedTime, err := NewUUIDv7()
		assert.NoError(t, err)
		assert.NotEqual(t, uuid.Nil, id)

		extractedTime := ExtractTimeFromUUIDv7(id)
		assert.WithinDuration(t, time.Now().UTC(), extractedTime, 2*time.Second)

		assert.Equal(t, generatedTime, extractedTime)
	})
}

func TestSlugify(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello World!", "hello-world"},
		{"  Go & PostgreSQL  ", "go-postgresql"},
		{"User---Profile", "user-profile"},
		{"Already-Slugified", "already-slugified"},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.expected, Slugify(tt.input))
	}
}

func TestDomainSlices(t *testing.T) {
	t.Run("GetMarketplaceTabs", func(t *testing.T) {
		assert.Contains(t, GetMarketplaceTabs("student"), "classes")
		assert.Contains(t, GetMarketplaceTabs("tutor"), "gigs")
	})

	t.Run("GetAcademicLevels", func(t *testing.T) {
		assert.NotEmpty(t, GetAcademicLevels())
	})

	t.Run("GetBookingsStatus", func(t *testing.T) {
		assert.NotEmpty(t, GetBookingsStatus())
	})

	t.Run("GetSubjectCategories", func(t *testing.T) {
		assert.NotEmpty(t, GetSubjectCategories())
	})

	t.Run("GetTutorQualificationTypes", func(t *testing.T) {
		assert.NotEmpty(t, GetTutorQualificationTypes())
	})
}

func TestGreetingMessage(t *testing.T) {
	greeting := GreetingMessage()
	validGreetings := []string{"Good morning", "Good afternoon", "Good evening", "Welcome back"}
	assert.Contains(t, validGreetings, greeting)
}

func TestEnvHelpers(t *testing.T) {
	os.Setenv("PROJECT_NAME", "Qlikrasen")
	os.Setenv("PROJECT_INITIALS", "QR")
	defer os.Unsetenv("PROJECT_NAME")
	defer os.Unsetenv("SCHOOL_INITIALS")

	assert.Equal(t, "Qlikrasen", ProjectName())
	assert.Equal(t, "QR", ShortName())
}

func TestStrictSanitize(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello <b>World</b>", "Hello World"},
		{"<script>alert('x')</script>", "alert('x')"},
		{"   spaced    text   ", "spaced text"},
		{"<div onclick='hack()'>Click</div>", "Click"},
		{"<IMG SRC=javascript:alert('XSS')>", ""},
		{"", ""},
	}

	for _, tt := range tests {
		got := strictSanitize(tt.input)
		if got != tt.expected {
			t.Errorf("StrictSanitize(%q) = %q; want %q", tt.input, got, tt.expected)
		}
	}
}

func TestAllowBasicHTML(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello <b>World</b>", "Hello <b>World</b>"},
		{"<i>italic</i> and <u>underline</u>", "<i>italic</i> and <u>underline</u>"},
		{"<a href='https://example.com'>link</a>", "<a href='https://example.com'>link</a>"},
		{"<script>alert('x')</script>", "alert('x')"},
		{"<div><b>Bold</b></div>", "<b>Bold</b>"},
		{"", ""},
	}

	for _, tt := range tests {
		got := allowBasicHTML(tt.input)
		if got != tt.expected {
			t.Errorf("AllowBasicHTML(%q) = %q; want %q", tt.input, got, tt.expected)
		}
	}
}

func TestNormalizeWhitespace(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"   spaced    text   ", "spaced text"},
		{"line\nbreak", "line break"},
		{"tabs\tand   spaces", "tabs and spaces"},
		{"", ""},
	}

	for _, tt := range tests {
		got := normalizeWhitespace(tt.input)
		if got != tt.expected {
			t.Errorf("NormalizeWhitespace(%q) = %q; want %q", tt.input, got, tt.expected)
		}
	}
}
