package form

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/assert"
	"qlikrasen/internal/pkg/validator"
)

func TestForm_Required(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("name=John&email="))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	f, _ := New(r)

	f.Required("name", "email", "missing_field")

	assert.False(t, f.Valid())
	assert.Equal(t, "This field cannot be blank", f.Validator.Errors["email"])
	assert.Equal(t, "This field cannot be blank", f.Validator.Errors["missing_field"])
}

func TestForm_ValidationHelpers(t *testing.T) {
	tests := []struct {
		name         string
		formData     url.Values
		validationFn func(*Form)
		wantValid    bool
		errorField   string
	}{
		{
			name:         "MinLength Valid",
			formData:     url.Values{"username": {"johndoe"}},
			validationFn: func(f *Form) { f.MinLength("username", 5) },
			wantValid:    true,
		},
		{
			name:         "MinLength Invalid",
			formData:     url.Values{"username": {"abc"}},
			validationFn: func(f *Form) { f.MinLength("username", 5) },
			wantValid:    false,
			errorField:   "username",
		},
		{
			name:         "MaxLength Valid",
			formData:     url.Values{"bio": {"short text"}},
			validationFn: func(f *Form) { f.MaxLength("bio", 20) },
			wantValid:    true,
		},
		{
			name:         "IsEmail Valid",
			formData:     url.Values{"email": {"test@qlikrasen.edu"}},
			validationFn: func(f *Form) { f.IsEmail("email") },
			wantValid:    true,
		},
		{
			name:         "IsEmail Invalid",
			formData:     url.Values{"email": {"not-an-email"}},
			validationFn: func(f *Form) { f.IsEmail("email") },
			wantValid:    false,
			errorField:   "email",
		},
		{
			name:         "IsValidGender Valid",
			formData:     url.Values{"gender": {string(database.IdentityGenderM)}},
			validationFn: func(f *Form) { f.IsValidGender("gender") },
			wantValid:    true,
		},
		{
			name:         "IsValidGender Invalid",
			formData:     url.Values{"gender": {"Other"}},
			validationFn: func(f *Form) { f.IsValidGender("gender") },
			wantValid:    false,
			errorField:   "Other",
		},
		{
			name:         "Matches Success",
			formData:     url.Values{"pass": {"secret"}, "confirm": {"secret"}},
			validationFn: func(f *Form) { f.Matches("pass", "confirm") },
			wantValid:    true,
		},
		{
			name:         "Matches Failure",
			formData:     url.Values{"pass": {"secret"}, "confirm": {"wrong"}},
			validationFn: func(f *Form) { f.Matches("pass", "confirm") },
			wantValid:    false,
			errorField:   "pass",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &Form{
				Data:      tt.formData,
				Validator: validator.New(),
			}
			tt.validationFn(f)
			assert.Equal(t, tt.wantValid, f.Valid())
			if !tt.wantValid {
				assert.Contains(t, f.Validator.Errors, tt.errorField)
			}
		})
	}
}

func TestForm_GetInt(t *testing.T) {
	formData := url.Values{
		"age":    {"25"},
		"weight": {"invalid"},
		"empty":  {""},
	}
	f := &Form{Data: formData, Validator: validator.New()}

	assert.Equal(t, 25, f.GetInt("age"))
	assert.True(t, f.Valid())

	assert.Equal(t, 0, f.GetInt("weight"))
	assert.False(t, f.Valid())
	assert.Contains(t, f.Validator.Errors["weight"], "must be a valid number")

	assert.Equal(t, 0, f.GetInt("empty"))
}

func TestForm_GenericNumbers(t *testing.T) {
	tests := []struct {
		name       string
		formData   url.Values
		validate   func(*Form)
		wantValid  bool
		errorField string
	}{
		{
			name:      "MinNumber Int Valid",
			formData:  url.Values{"capacity": {"10"}},
			validate:  func(f *Form) { f.MinNumber("capacity", 5) },
			wantValid: true,
		},
		{
			name:       "MinNumber Int Invalid",
			formData:   url.Values{"capacity": {"2"}},
			validate:   func(f *Form) { f.MinNumber("capacity", 5) },
			wantValid:  false,
			errorField: "capacity",
		},
		{
			name:      "MaxNumber Float Valid",
			formData:  url.Values{"price": {"15.50"}},
			validate:  func(f *Form) { f.MaxNumber("price", 20.0) },
			wantValid: true,
		},
		{
			name:       "MaxNumber Float Invalid",
			formData:   url.Values{"price": {"25.99"}},
			validate:   func(f *Form) { f.MaxNumber("price", 20.0) },
			wantValid:  false,
			errorField: "price",
		},
		{
			name:       "Invalid Int Format",
			formData:   url.Values{"capacity": {"abc"}},
			validate:   func(f *Form) { f.GetNumber[int]("capacity") },
			wantValid:  false,
			errorField: "capacity",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &Form{
				Data:      tt.formData,
				Validator: validator.New(),
			}
			tt.validate(f)
			assert.Equal(t, tt.wantValid, f.Valid())
			if !tt.wantValid {
				assert.Contains(t, f.Validator.Errors, tt.errorField)
			}
		})
	}
}
