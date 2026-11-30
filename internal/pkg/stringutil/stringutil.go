// Package stringutil contains helper function for string manipulation and conversions.
package stringutil

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/envutil"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

var (
	htmlTagRegex     = regexp.MustCompile(`(?i)<[^>]*>`)
	allowedTagsRegex = regexp.MustCompile(`(?i)</?(b|i|u|em|strong)(\s+[^>]*)?>`)
	aTagRegex        = regexp.MustCompile(`(?i)<a(\s+[^>]*)?>|</a>`)
	hrefAttrRegex    = regexp.MustCompile(`(?i)href\s*=\s*['"]([^'"]*)['"]`)
	ValidPhoneRegex  = regexp.MustCompile(`^[0-9]{12}$`)
	nonDigitRegex    = regexp.MustCompile(`\D`)
)

func LegalLastUpdated() string {
	return "October 21st, 2026"
}

// ProjectName returns the project name from the environment.
func ProjectName() string {
	return os.Getenv("PROJECT_NAME")
}

// ShortName returns the short abbreviated name
func ShortName() string {
	return os.Getenv("PROJECT_INITIALS")
}

func SupportPhone() string {
	return envutil.GetEnvOrFile("CONTACT_PHONE")
}

func SupportEmail() string {
	return envutil.GetEnvOrFile("SUPPORT_EMAIL")
}

// HumaniseWord replaces dashes with spaces in strings
func HumaniseWord(input string) string {
	return strings.ReplaceAll(input, "_", " ")
}

// FormatShortID truncate UUIDs
func FormatShortID(id string) string {
	if len(id) >= 8 {
		return strings.ToUpper(id[:8])
	}
	return strings.ToUpper(id)
}

// CapitaliseString capitalises the first letter of each word in a string.
func CapitaliseString(input string) string {
	caser := cases.Title(language.English)
	return caser.String(input)
}

// ConvertStringToFloat converts a string to a float64.
func ConvertStringToFloat(value string) (float64, error) {
	floatValue, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0.0, err
	}
	return floatValue, nil
}

// ConvertFloatToString converts a string to a float64.
func ConvertFloatToString(value float64) string {
	return fmt.Sprintf("%.2f", value)
}

func NormaliseCurrency(currency string) string {
	dbCurrency := money.MWK
	upperCurrency := strings.ToUpper(currency)

	if strings.Contains(money.USD, upperCurrency) {
		dbCurrency = money.USD
	} else if strings.Contains(money.MWK, upperCurrency) {
		dbCurrency = money.MWK
	}

	return dbCurrency
}

func HandleExchangeRates(amount int64, currency, usdToMw string) (finalAmount, exchangeRate string) {
	exchangeRateVal := 1.0000
	finalMWKAmount := amount

	if strings.ToUpper(currency) == money.USD {
		rate, parseErr := ConvertStringToFloat(usdToMw)
		if parseErr == nil && rate > 0 {
			exchangeRateVal = rate
		}

		verifiedAmountM := money.New(int64(amount), money.USD)
		finalMWKAmount = verifiedAmountM.Multiply(int64(exchangeRateVal)).Amount()
	}

	finalAmount = fmt.Sprintf("%d", finalMWKAmount)
	exchangeRate = fmt.Sprintf("%.4f", exchangeRateVal)

	return finalAmount, exchangeRate
}

func ToMoney(value, currency string) *money.Money {
	amount, _ := ConvertStringToFloat(value)
	if currency == "" {
		currency = money.MWK
	}

	return money.NewFromFloat(amount, currency)
}

func FromMoney(m *money.Money) string {
	return fmt.Sprintf("%.2f", m.AsMajorUnits())
}

func FormatMoney(value, currency string) string {
	m := ToMoney(value, currency)

	return m.Display()
}

func SanitizeAndParsePrice(priceStr, currency string) (*money.Money, error) {
	if currency == "" {
		currency = money.MWK
	}

	cleanStr := strings.TrimSpace(strings.ReplaceAll(priceStr, ",", ""))

	if cleanStr == "" {
		return nil, fmt.Errorf("price cannot be empty")
	}

	floatVal, err := ConvertStringToFloat(cleanStr)
	if err != nil || math.IsNaN(floatVal) || math.IsInf(floatVal, 0) {
		return nil, fmt.Errorf("invalid price format")
	}

	if floatVal <= 0 {
		return nil, fmt.Errorf("price must be greater than zero")
	}

	if floatVal > 10000000.00 {
		return nil, fmt.Errorf("price exceeds maximum allowable limit")
	}

	return ToMoney(cleanStr, currency), nil
}

func DaysOfWeek() []string {
	return []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
}

func ThreeWordDaysOfWeek() []string {
	return []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
}

func ShortDaysOfWeek() []string {
	return []string{"S", "M", "T", "W", "T", "F", "S"}
}

func FormatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// GetDayName converts a day index string (0-6) to its full name.
// Returns an empty string if the index is invalid or empty.
func GetDayName(dayIdxStr string) string {
	if dayIdxStr == "" {
		return ""
	}

	idx, err := ConvertStringToInt(dayIdxStr)
	if err != nil {
		return ""
	}

	days := ThreeWordDaysOfWeek()
	if idx < 0 || idx >= len(days) {
		return ""
	}

	return days[idx]
}

// GetCategoryName provides a formatted string for the category slug.
func GetCategoryName(slug string) string {
	if slug == "" {
		return ""
	}
	return CapitaliseString(slug)
}

func ParseTime(t string) (time.Time, error) {
	layout := "15:04"
	return time.Parse(layout, t)
}

func FormatTime(t time.Time) string {
	return t.Format("15:04")
}

func DateString(date time.Time) string {
	return date.Format("Jan 02, 2006")
}

// FormatChatTime returns "15:04" for today, or "Jan 02, 15:04" for older messages.
func FormatChatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	now := time.Now()
	if t.Year() == now.Year() && t.Month() == now.Month() && t.Day() == now.Day() {
		return t.Format("15:04")
	}

	if t.Year() != now.Year() {
		return t.Format("Jan 02 2006, 15:04")
	}

	return t.Format("Jan 02, 15:04")
}

// FormatLastSeen returns a relative time string (e.g., "5m ago", "Yesterday at 3 PM")
func FormatLastSeen(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	now := time.Now()
	dur := now.Sub(t)

	if dur < time.Minute {
		return "just now"
	}
	if dur < time.Hour {
		return fmt.Sprintf("%dm ago", int(dur.Minutes()))
	}

	y, m, d := t.Date()
	ny, nm, nd := now.Date()

	if y == ny && m == nm && d == nd {
		if dur < 12*time.Hour {
			return fmt.Sprintf("%dh ago", int(dur.Hours()))
		}
		return "Today at " + t.Format("15:04")
	}

	yesterday := now.AddDate(0, 0, -1)
	yy, ym, yd := yesterday.Date()
	if y == yy && m == ym && d == yd {
		return "Yesterday at " + t.Format("15:04")
	}

	if y == ny {
		return t.Format("Jan 02 at 15:04")
	}

	return t.Format("Jan 02, 2006")
}

func FormatValue(val any) string {
	if val == nil {
		return ""
	}
	return fmt.Sprintf("%v", val)
}

// ConvertStringToInt converts a string to an int.
func ConvertStringToInt(value string) (int, error) {
	intValue, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, err
	}
	return intValue, nil
}

// ConvertStringToInt64 converts a string to an int64.
func ConvertStringToInt64(value string) (int64, error) {
	intValue, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, err
	}
	return intValue, nil
}

func ConvertIntToString(value int) string {
	return strconv.Itoa(value)
}

func ConvertToPercentage(value string) float64 {
	fVal, _ := ConvertStringToFloat(value)

	return fVal * 100
}

// ShowIf returns the string s if condition is true, otherwise returns empty string
func ShowIf(condition bool, s string) string {
	if condition {
		return s
	}
	return ""
}

// NewUUIDv7 generates a new UUIDv7 and returns the ID and its internal UTC timestamp.
// Used for all new records to ensure DB and Application clocks are synced.
func NewUUIDv7() (uuid.UUID, time.Time, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, time.Time{}, err
	}
	return id, ExtractTimeFromUUIDv7(id), nil
}

// ExtractTimeFromUUIDv7 decodes the 48-bit UNIX timestamp and forces UTC.
func ExtractTimeFromUUIDv7(id uuid.UUID) time.Time {
	ms := int64(id[0])<<40 | int64(id[1])<<32 | int64(id[2])<<24 |
		int64(id[3])<<16 | int64(id[4])<<8 | int64(id[5])
	return time.UnixMilli(ms).UTC()
}

// Slugify converts a string into a URL-friendly slug.
func Slugify(input string) string {
	slug := strings.ToLower(input)

	re := regexp.MustCompile(`[^a-z0-9\s-]`)
	slug = re.ReplaceAllString(slug, "")

	re = regexp.MustCompile(`[\s-]+`)
	slug = re.ReplaceAllString(slug, "-")

	return strings.Trim(slug, "-")
}

func NormalizePhone(phone string) string {
	digits := nonDigitRegex.ReplaceAllString(phone, "")
	digits = strings.TrimPrefix(digits, "0")

	if len(digits) > 9 {
		return digits[len(digits)-9:]
	}

	return digits
}

// GreetingMessage provides time specific greetings
func GreetingMessage() string {
	hour := time.Now().Hour()
	greeting := "Welcome back"

	if hour < 12 {
		greeting = "Good morning"
	} else if hour < 18 {
		greeting = "Good afternoon"
	} else {
		greeting = "Good evening"
	}

	return greeting
}

func GetMarketplaceTabs(role string) []string {
	if role != string(database.IdentityUserRoleStudent) {
		return []string{"", "tutors", "classes", "products", "gigs"}
	}
	return []string{"", "tutors", "classes", "products"}
}

func GetAcademicLevels() []database.IdentityEducationLevel {
	return []database.IdentityEducationLevel{
		database.IdentityEducationLevelGeneral,
		database.IdentityEducationLevelTertiary,
		database.IdentityEducationLevelPrimary,
		database.IdentityEducationLevelSecondary,
	}
}

func GetBookingsStatus() []database.TutoringBookingStatus {
	return []database.TutoringBookingStatus{
		database.TutoringBookingStatusAwaitingPayment,
		database.TutoringBookingStatusPending,
		database.TutoringBookingStatusCompleted,
		database.TutoringBookingStatusCancelled,
		database.TutoringBookingStatusDisputed,
		database.TutoringBookingStatusSettled,
	}
}

func GetSubjectCategories() []database.SubjectsSubjectCategory {
	return []database.SubjectsSubjectCategory{
		database.SubjectsSubjectCategoryAcademic,
		database.SubjectsSubjectCategoryProgramming,
		database.SubjectsSubjectCategoryTechnology,
		database.SubjectsSubjectCategoryBusiness,
		database.SubjectsSubjectCategoryLanguage,
		database.SubjectsSubjectCategoryCreative,
		database.SubjectsSubjectCategoryTechnical,
		database.SubjectsSubjectCategoryVocational,
		database.SubjectsSubjectCategoryOther,
	}
}

func GetTutorQualificationTypes() []database.SubjectsQualificationType {
	return []database.SubjectsQualificationType{
		database.SubjectsQualificationTypeCertificate,
		database.SubjectsQualificationTypeDegree,
		database.SubjectsQualificationTypeLicense,
		database.SubjectsQualificationTypeTranscript,
		database.SubjectsQualificationTypeOther,
	}
}

func SanitizePlain(input string) string {
	return strictSanitize(input)
}

func SanitizeRich(input string) string {
	return allowBasicHTML(input)
}

// strictSanitize removes all html tags but keeps their inner text, and escapes special characters.
func strictSanitize(input string) string {
	if input == "" {
		return ""
	}
	clean := htmlTagRegex.ReplaceAllString(input, "")
	clean = normalizeWhitespace(clean)
	return clean
}

// allowBasicHTML keeps <b>, <i>, <u>, <em>, <strong>, <a href="..."> tags, strips others.
func allowBasicHTML(input string) string {
	if input == "" {
		return ""
	}

	placeholder := "###SAFE_TAG_###"

	allowedTags := allowedTagsRegex.FindAllString(input, -1)
	inputWithPlaceholders := allowedTagsRegex.ReplaceAllString(input, placeholder)

	var aTagsToRestore []string

	aTagMatches := aTagRegex.FindAllStringIndex(inputWithPlaceholders, -1)

	inputWithoutATags := aTagRegex.ReplaceAllString(inputWithPlaceholders, "###A_TAG_PLACEHOLDER_###")

	for _, match := range aTagMatches {
		tag := inputWithPlaceholders[match[0]:match[1]]

		sanitizedTag := hrefAttrRegex.ReplaceAllStringFunc(tag, func(s string) string {
			matches := hrefAttrRegex.FindStringSubmatch(s)
			if len(matches) > 1 {
				href := matches[1]
				if strings.HasPrefix(strings.ToLower(href), "http://") || strings.HasPrefix(strings.ToLower(href), "https://") {
					return s
				}
			}
			return ""
		})

		if strings.TrimSpace(sanitizedTag) != "" || strings.ToLower(sanitizedTag) == "</a>" {
			aTagsToRestore = append(aTagsToRestore, sanitizedTag)
		} else {
			aTagsToRestore = append(aTagsToRestore, "")
		}
	}

	escapedOutput := htmlTagRegex.ReplaceAllString(inputWithoutATags, "")

	for _, tag := range aTagsToRestore {
		escapedOutput = strings.Replace(escapedOutput, "###A_TAG_PLACEHOLDER_###", tag, 1)
	}

	for _, tag := range allowedTags {
		escapedOutput = strings.Replace(escapedOutput, placeholder, tag, 1)
	}

	return normalizeWhitespace(escapedOutput)
}

// normalizeWhitespace trims leading/trailing spaces and collapses multiple spaces into one.
func normalizeWhitespace(input string) string {
	if input == "" {
		return ""
	}
	clean := strings.ReplaceAll(input, "\t", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	clean = strings.ReplaceAll(clean, "\r", " ")
	clean = regexp.MustCompile(`\s+`).ReplaceAllString(clean, " ")
	return strings.TrimSpace(clean)
}
