package envutil

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"qlikrasen/internal/pkg/assert"
)

func TestGetEnvOrFile(t *testing.T) {
	t.Run("Reads standard env var", func(t *testing.T) {
		expected := "my-database-host"
		os.Setenv("TEST_DB_HOST", "  "+expected+"  ")
		defer os.Unsetenv("TEST_DB_HOST")

		result := GetEnvOrFile("TEST_DB_HOST")
		assert.Equal(t, expected, result)
		assert.NotContains(t, result, " ")
	})

	t.Run("Reads from file if key contains secrets", func(t *testing.T) {
		tempDir := t.TempDir()
		secretFile := filepath.Join(tempDir, "db_secrets.txt")
		expectedSecret := "super-secret-password"

		err := os.WriteFile(secretFile, []byte(expectedSecret+"\n"), 0o600)
		assert.NoError(t, err)

		result := GetEnvOrFile(secretFile)
		assert.Equal(t, expectedSecret, result)
	})

	t.Run("Panics if secret file cannot be read", func(t *testing.T) {
		defer func() {
			r := recover()
			assert.NotEmpty(t, r)
			assert.Contains(t, r.(string), "failed to read secret file")
		}()

		GetEnvOrFile("/tmp/does-not-exist-secrets.txt")
	})
}

func TestToggleEnvOrSecret(t *testing.T) {
	t.Run("Prioritizes fileEnv over envVar", func(t *testing.T) {
		tempDir := t.TempDir()
		secretFile := filepath.Join(tempDir, "my_secrets.txt")
		os.WriteFile(secretFile, []byte("file-value"), 0o600)

		result := ToggleEnvOrSecret(secretFile, "fallback-env-value")
		assert.Equal(t, "file-value", result)
	})

	t.Run("Falls back to envVar if fileEnv is empty", func(t *testing.T) {
		result := ToggleEnvOrSecret("", "fallback-env-value")
		assert.Equal(t, "fallback-env-value", result)
	})

	t.Run("Returns empty if both are empty", func(t *testing.T) {
		result := ToggleEnvOrSecret("", "")
		assert.Equal(t, "", result)
	})
}

func TestValidateEnvVars(t *testing.T) {
	requiredVars := []string{
		"DB_HOST", "DB_PORT", "DB_NAME", "DB_USERNAME", "PORT",
		"DOMAIN", "GOOSE_DRIVER", "GOOSE_MIGRATION_DIR",
		"SUPERUSER_EMAIL", "ENV", "PROJECT_NAME", "RANDOM_HEX",
	}

	t.Run("Succeeds when all vars are set", func(t *testing.T) {
		for _, v := range requiredVars {
			os.Setenv(v, "test-value")
			defer os.Unsetenv(v)
		}

		logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
		ValidateEnvVars(logger)
	})

	t.Run("Exits when variable is missing", func(t *testing.T) {
		if os.Getenv("BE_CRASHER") == "1" {
			os.Unsetenv("DB_HOST")

			logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
			ValidateEnvVars(logger)
			return
		}

		cmd := exec.Command(os.Args[0], "-test.run=TestValidateEnvVars/Exits_when_variable_is_missing")
		cmd.Env = append(os.Environ(), "BE_CRASHER=1")

		err := cmd.Run()

		if e, ok := err.(*exec.ExitError); ok && !e.Success() {
			return
		}

		t.Fatalf("process ran with err %v, want exit status 1", err)
	})
}
