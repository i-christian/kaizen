// Package form contains form validation logic
package form

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/validator"
)

var validUsernameRx = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

// Number represents all valid integer and float types for form validation.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}

// Form wraps request data and validation errors.
type Form struct {
	Data      url.Values
	Validator *validator.Validator
}

// Create makes a new empty form
func Create() *Form {
	return &Form{
		Data:      url.Values{},
		Validator: validator.New(),
	}
}

// Set fills a specific form field value
func (f *Form) Set(key, value string) {
	f.Data.Set(key, value)
}

// New parses the form data from the request and returns a Form struct.
func New(r *http.Request) (*Form, error) {
	err := r.ParseForm()
	if err != nil {
		return nil, err
	}
	return &Form{
		Data:      r.PostForm,
		Validator: validator.New(),
	}, nil
}

// Valid returns true if there are no errors.
func (f *Form) Valid() bool {
	return f.Validator.Valid()
}

// Get retrieves a specific field value.
func (f *Form) Get(key string) string {
	return stringutil.SanitizeRich(f.Data.Get(key))
}

// PasswordField retrieves a password field value.
func (f *Form) PasswordField(key string) string {
	return f.Data.Get(key)
}

// Required checks that specific fields are present and not empty.
func (f *Form) Required(fields ...string) {
	for idx := range fields {
		value := f.Get(fields[idx])
		if strings.TrimSpace(value) == "" {
			f.Validator.AddError(fields[idx], "This field cannot be blank")
		}
	}
}

// MinLength checks that a specific field is at least d characters long.
func (f *Form) MinLength(field string, d int) {
	value := f.Get(field)
	if utf8.RuneCountInString(value) < d {
		f.Validator.AddError(field, fmt.Sprintf("This field must be at least %d characters long", d))
	}
}

// MaxLength checks that a specific field is at most d characters long.
func (f *Form) MaxLength(field string, d int) {
	value := f.Get(field)
	if utf8.RuneCountInString(value) > d {
		f.Validator.AddError(field, fmt.Sprintf("This field must not be more than %d characters long", d))
	}
}

// ExactLength checks that a specific field is equal to d characters long.
func (f *Form) ExactLength(field string, d int) {
	value := f.Get(field)
	if utf8.RuneCountInString(value) != d {
		f.Validator.AddError(field, fmt.Sprintf("This field must be exactly %d characters long", d))
	}
}

// IsValidToken checks if action token is of valid length.
func (f *Form) IsValidToken(field string) {
	value := f.Get(field)
	if len(value) != 26 {
		f.Validator.AddError(field, fmt.Sprintf("This value must be exactly %d characters long", 26))
	}
}

// IsEmail checks if the field is a valid email address.
func (f *Form) IsEmail(field string) {
	value := f.Get(field)
	if value != "" {
		if !validator.VerifyEmail(value) {
			f.Validator.AddError(field, "This field must be a valid email address")
		}
	}
}

// IsPhone checks if the field is a valid phone number.
func (f *Form) IsPhone(field string) {
	value := f.Get(field)
	if value != "" {
		if !stringutil.ValidPhoneRegex.MatchString(value) {
			f.Validator.AddError(field, "This field must be a valid phone number")
		}
	}
}

func (f *Form) IsValidUsername(field string) {
	value := f.Get(field)
	role := f.Get("role")

	if !validUsernameRx.MatchString(value) {
		f.Validator.AddError(field, "Only letters, numbers, and underscores allowed")
		return
	}

	lowerVal := strings.ToLower(value)
	lowerRole := strings.ToLower(role)

	if strings.HasPrefix(lowerVal, "admin") && lowerRole != "admin" {
		f.Validator.AddError(field, "Usernames cannot start with 'admin'")
	}

	if strings.HasPrefix(lowerVal, "support") && lowerRole != "support" {
		f.Validator.AddError(field, "Usernames cannot start with 'support'")
	}

	if strings.HasPrefix(lowerVal, "system") {
		f.Validator.AddError(field, "Usernames cannot start with 'system'")
	}

	reservedNames := map[string]bool{
		"tutor":      true,
		"student":    true,
		"staff":      true,
		"moderator":  true,
		"supervisor": true,
	}

	if reservedNames[lowerVal] {
		f.Validator.AddError(field, "This username is reserved and cannot be used")
	}
}

// IsValidGender checks if a valid gender option was chosen
func (f *Form) IsValidGender(field string) {
	value := f.Get(field)
	if value != "" {
		if value != string(database.IdentityGenderF) && value != string(database.IdentityGenderM) {
			f.Validator.AddError(value, "This field must be a valid gender (M/F)")
		}
	}
}

// IsValidRole checks if an acceptable role was chosen
func (f *Form) IsValidRole(field string) {
	value := f.Get(field)
	if value != "" {
		if value != string(database.IdentityUserRoleStudent) && value != string(database.IdentityUserRoleSupport) && value != string(database.IdentityUserRoleTutor) {
			f.Validator.AddError(value, "This field must be a valid user role")
		}
	}
}

// IsValidPaymentMethod checks if a valid payment option was chosen
func (f *Form) IsValidPaymentMethod(field string) {
	value := f.Get(field)
	if value != "" {
		if value != string(database.PaymentsPaymentProviderMobileMoney) && value != string(database.PaymentsPaymentProviderCash) && value != string(database.PaymentsPaymentProviderBankTransfer) {
			f.Validator.AddError(value, "This field must be a valid payment method")
		}
	}
}

// Matches checks that two fields match (e.g. password and confirm_password)
func (f *Form) Matches(field string, matchField string) {
	value := f.Get(field)
	matchValue := f.Get(matchField)
	if value != "" && value != matchValue {
		f.Validator.AddError(field, "Values do not match")
	}
}

func (f *Form) GetInt(field string) int {
	value := f.Get(field)
	if value == "" {
		return 0
	}

	i, err := strconv.Atoi(value)
	if err != nil {
		f.Validator.AddError(field, "This field must be a valid number")
		return 0
	}

	return i
}

// GetNumber retrieves, parses, and validates a numeric field.
func (f *Form) GetNumber[T Number](field string) T {
	value := strings.TrimSpace(f.Get(field))
	if value == "" {
		return 0
	}

	var result T
	switch any(result).(type) {
	case float32, float64:
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil {
			f.Validator.AddError(field, "This field must be a valid number")
			return 0
		}
		return T(parsed)
	default:
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			f.Validator.AddError(field, "This field must be a valid integer")
			return 0
		}
		return T(parsed)
	}
}

// MinNumber checks that a numeric field is at least the given minimum.
func (f *Form) MinNumber[T Number](field string, min T) {
	val := f.GetNumber[T](field)

	if f.Validator.Errors[field] == "" && val < min {
		f.Validator.AddError(field, fmt.Sprintf("This field must be at least %v", min))
	}
}

// MaxNumber checks that a numeric field is at most the given maximum.
func (f *Form) MaxNumber[T Number](field string, max T) {
	val := f.GetNumber[T](field)

	if f.Validator.Errors[field] == "" && val > max {
		f.Validator.AddError(field, fmt.Sprintf("This field must not be greater than %v", max))
	}
}
