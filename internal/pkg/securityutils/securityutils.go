// Package securityutils contains helper functions used for the application auth, and security
package securityutils

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/sessionstore"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

type (
	cookieName string
	sessionKey string
	contextKey string
	User       struct {
		Role       string
		UserID     uuid.UUID
		IsVerified bool
		IsDeleted  bool
		Email      string
		Timezone   string
		Status     database.IdentityUserStatus
	}
)

// cookieName is a specified session cookie name
const sessionCookie cookieName = "session_id"

// UserSessionKey is the key that identifies a user authentication in the sessions table
const UserSessionKey sessionKey = "authenticatedUser"

// UserContextKey is the key for the user value in the context.
const UserContextKey contextKey = "user"

// GetUserFromContext retrieves the User struct from the request's context.
func GetUserFromContext(ctx context.Context) (User, bool) {
	user, ok := ctx.Value(UserContextKey).(User)
	if !ok {
		return User{}, false
	}

	return user, true
}

// GetIPAddress returns the host IP address from r.RemoteAddr
func GetIPAddress(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", err
	}

	return host, nil
}

func IsValidSignature(body []byte, signature, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expectedMAC := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(signature), []byte(expectedMAC))
}

// HashPassword takes a plaintext password and returns its bcrypt hash.
func HashPassword(password string) (string, error) {
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hashedBytes), nil
}

// VerifyPassword compares a bcrypt-hashed password with a plaintext password.
func VerifyPassword(hashedPassword, providedPassword string) error {
	return bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(providedPassword))
}

// GenerateStringAndHash creates a cryptographically secure 32 byte token hash, and a 26 byte plainText string
func GenerateStringAndHash() (plainText string, tokenHash []byte) {
	plainText = rand.Text()
	hash := sha256.Sum256([]byte(plainText))

	tokenHash = hash[:]

	return plainText, tokenHash
}

// CreateUsername creates a user random username on signup
func CreateUsername(role string) string {
	plain, _ := GenerateStringAndHash()

	return fmt.Sprintf("%s_%s", stringutil.CapitaliseString(role), strings.ToLower(plain[:6]))
}

// ConfigureSessionManager configures the postgres store based session manager.
//
// It accepts a database connection and domain params and returns a pointer to the sessionManager
func ConfigureSessionManager(db *sql.DB, domain string) *scs.SessionManager {
	// NOTE: we have to first register the custom type with the encoding/gob package.
	gob.Register(User{})

	sessionManager := scs.New()
	sessionManager.Store = sessionstore.NewWithCleanupInterval(db, 15*time.Minute)

	secureFlag := os.Getenv("ENV") == "production"
	domainVal := ""
	if os.Getenv("ENV") == "production" {
		domainVal = domain
	}

	sessionManager.Lifetime = 7 * 24 * time.Hour
	sessionManager.IdleTimeout = 6 * time.Hour
	sessionManager.Cookie.Name = string(sessionCookie)
	sessionManager.Cookie.Domain = domainVal
	sessionManager.Cookie.HttpOnly = true
	sessionManager.Cookie.Path = "/"
	sessionManager.Cookie.Persist = false
	sessionManager.Cookie.SameSite = http.SameSiteLaxMode
	sessionManager.Cookie.Secure = secureFlag
	sessionManager.Cookie.Partitioned = true

	return sessionManager
}

func SecretKey() ([]byte, error) {
	secretKey, err := hex.DecodeString(envutil.GetEnvOrFile("RANDOM_HEX"))
	if err != nil {
		return nil, errors.New("missing random hex")
	}

	if len(secretKey) != 32 {
		return nil, errors.New("invalid encryption key length, must be 32 bytes")
	}

	return secretKey, nil
}

// EncryptSymmetric encrypts plain text using AES-256-GCM.
// Requires a 32-byte key set.
func EncryptSymmetric(plaintext string) (string, error) {
	key, err := SecretKey()
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptSymmetric decrypts AES-256-GCM encrypted text.
func DecryptSymmetric(encryptedText string) (string, error) {
	key, err := SecretKey()
	if err != nil {
		return "", err
	}

	ciphertext, err := base64.StdEncoding.DecodeString(encryptedText)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", errors.New("ciphertext too short")
	}

	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}

// MaskAccount returns a masked version of the account number for UI display (e.g., ******7890)
func MaskAccount(account string) string {
	if len(account) <= 4 {
		return "****"
	}

	return account[0:2] + "****" + account[len(account)-4:]
}

func ConfigureGoogleOauth() *oauth2.Config {
	appURL := envutil.GetEnvOrFile("APP_URL")

	return &oauth2.Config{
		RedirectURL:  fmt.Sprintf("%s/auth/google/callback", appURL),
		ClientID:     envutil.GetEnvOrFile("GOOGLE_CLIENT_ID"),
		ClientSecret: envutil.GetEnvOrFile("GOOGLE_CLIENT_SECRET"),
		Scopes:       []string{"https://www.googleapis.com/auth/userinfo.email", "https://www.googleapis.com/auth/userinfo.profile"},
		Endpoint:     google.Endpoint,
	}
}
