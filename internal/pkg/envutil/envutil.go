// Package envutil provides helper functions for handling environment variables and secrets
package envutil

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// ValidateEnvVars checks if required env vars are all set during server startup
func ValidateEnvVars(logger *slog.Logger) {
	requiredVars := []string{"DB_HOST", "DB_PORT", "DB_NAME", "DB_USERNAME", "PORT", "DOMAIN", "GOOSE_DRIVER", "GOOSE_MIGRATION_DIR", "SUPERUSER_EMAIL", "ENV", "PROJECT_NAME", "RANDOM_HEX"}
	for _, v := range requiredVars {
		if os.Getenv(v) == "" {
			logger.Error(fmt.Sprintf("Environment variable %s is required", v))
			os.Exit(1)
		}
	}
}

// ToggleEnvOrSecret chooses between secretfile or environment variable
func ToggleEnvOrSecret(fileEnv, envVar string) string {
	var value string
	if filePath := fileEnv; filePath != "" {
		value = GetEnvOrFile(filePath)
	} else if envVal := envVar; envVal != "" {
		value = envVal
	}

	return value
}

// GetEnvOrFile returns the value of the environment variable `key`.
// If `key_FILE` exists, it will read the file at that path and return its contents.
func GetEnvOrFile(key string) string {
	var filePath string
	if strings.Contains(key, "secrets") {
		filePath = key
	}

	if filePath != "" {
		data, err := os.ReadFile(strings.TrimSpace(filePath))
		if err != nil {
			panic("failed to read secret file for " + key + ": " + err.Error())
		}
		return strings.TrimSpace(string(data))
	}

	return strings.TrimSpace(os.Getenv(key))
}
