package securityutils

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"testing"

	"qlikrasen/internal/pkg/assert"

	"github.com/google/uuid"
)

func TestGetUserFromContext(t *testing.T) {
	t.Run("Extracts existing user", func(t *testing.T) {
		expectedUser := User{
			Role:       "admin",
			UserID:     uuid.New(),
			Email:      "admin@test.com",
			IsVerified: true,
		}

		ctx := context.WithValue(context.Background(), UserContextKey, expectedUser)
		user, ok := GetUserFromContext(ctx)

		assert.True(t, ok)
		assert.Equal(t, expectedUser, user)
	})

	t.Run("Fails when user is missing", func(t *testing.T) {
		ctx := context.Background()
		user, ok := GetUserFromContext(ctx)

		assert.False(t, ok)
		assert.Equal(t, User{}, user)
	})
}

func TestGetIPAddress(t *testing.T) {
	t.Run("Valid address with port", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "192.168.1.1:12345"

		ip, err := GetIPAddress(req)
		assert.NoError(t, err)
		assert.Equal(t, "192.168.1.1", ip)
	})

	t.Run("Invalid address without port", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "192.168.1.1"

		ip, err := GetIPAddress(req)
		assert.Error(t, err)
		assert.Equal(t, "", ip)
	})
}

func TestIsValidSignature(t *testing.T) {
	secret := "my-super-secret-key"
	body := []byte(`{"event":"payment_success"}`)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	validSignature := hex.EncodeToString(mac.Sum(nil))

	assert.True(t, IsValidSignature(body, validSignature, secret))
	assert.False(t, IsValidSignature(body, "invalid-signature", secret))
}

func TestPasswordHashing(t *testing.T) {
	password := "secure_password_123!"

	hashed, err := HashPassword(password)
	assert.NoError(t, err)
	assert.NotEmpty(t, hashed)

	err = VerifyPassword(hashed, password)
	assert.NoError(t, err)

	err = VerifyPassword(hashed, "wrong_password")
	assert.Error(t, err)
}

func TestGenerateStringAndHash(t *testing.T) {
	plain, hash := GenerateStringAndHash()

	assert.NotEmpty(t, plain)
	assert.Len(t, hash, 32)
}

func TestCreateUsername(t *testing.T) {
	username := CreateUsername("student")

	assert.True(t, strings.HasPrefix(username, "Student_"))
	assert.True(t, len(username) > len("Student_"))
}

func TestConfigureSessionManager(t *testing.T) {
	db, _ := sql.Open("postgres", "dummy")

	os.Setenv("ENV", "production")
	defer os.Unsetenv("ENV")

	sm := ConfigureSessionManager(db, "qlikrasen.com")

	assert.NotNil(t, sm)
	assert.Equal(t, "qlikrasen.com", sm.Cookie.Domain)
	assert.True(t, sm.Cookie.Secure)
	assert.True(t, sm.Cookie.HttpOnly)
}

func TestEncryptionSymmetric(t *testing.T) {
	validHexKey := "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	os.Setenv("RANDOM_HEX", validHexKey)
	defer os.Unsetenv("RANDOM_HEX")

	plaintext := "sensitive_data"

	encrypted, err := EncryptSymmetric(plaintext)
	assert.NoError(t, err)
	assert.NotEmpty(t, encrypted)
	assert.NotEqual(t, plaintext, encrypted)

	decrypted, err := DecryptSymmetric(encrypted)
	assert.NoError(t, err)
	assert.Equal(t, plaintext, decrypted)
}

func TestMaskAccount(t *testing.T) {
	assert.Equal(t, "****", MaskAccount("123"))
	assert.Equal(t, "12****7890", MaskAccount("1234567890"))
	assert.Equal(t, "AB****WXYZ", MaskAccount("ABCDEFGHWXYZ"))
}

func TestConfigureGoogleOauth(t *testing.T) {
	os.Setenv("APP_URL", "http://localhost:8080")
	os.Setenv("GOOGLE_CLIENT_ID", "dummy_client_id")
	os.Setenv("GOOGLE_CLIENT_SECRET", "dummy_secret")
	defer os.Unsetenv("APP_URL")
	defer os.Unsetenv("GOOGLE_CLIENT_ID")
	defer os.Unsetenv("GOOGLE_CLIENT_SECRET")

	config := ConfigureGoogleOauth()

	assert.NotNil(t, config)
	assert.Equal(t, "dummy_client_id", config.ClientID)
	assert.Equal(t, "dummy_secret", config.ClientSecret)
	assert.Equal(t, "http://localhost:8080/auth/google/callback", config.RedirectURL)
	assert.Contains(t, config.Scopes, "https://www.googleapis.com/auth/userinfo.email")
}
