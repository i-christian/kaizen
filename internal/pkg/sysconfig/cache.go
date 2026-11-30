package sysconfig

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
)

// Cache holds the thread-safe global system settings
type Cache struct {
	mu       sync.RWMutex
	queries  *database.Queries
	logger   *slog.Logger
	settings database.GetSystemSettingsRow
}

func NewCache(queries *database.Queries, logger *slog.Logger) *Cache {
	return &Cache{
		queries: queries,
		logger:  logger,
	}
}

// Load fetches the latest settings from the database and updates the cache.
func (c *Cache) Load(ctx context.Context) error {
	settings, err := c.queries.GetSystemSettings(ctx)
	if err != nil {
		errutil.LogError(c.logger, errutil.LogDetails{
			Message: "failed to load system settings into cache",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.settings = settings

	errutil.LogInfo(c.logger, errutil.LogDetails{
		Message: "system settings cache loaded successfully",
		Details: map[string]string{
			"version": fmt.Sprint(settings.Version),
		},
	})
	return nil
}

// Get returns a copy of the current system settings.
func (c *Cache) Get() database.GetSystemSettingsRow {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings
}

// Refresh is a wrapper around Load used when settings are updated to refresh cache data
func (c *Cache) Refresh(ctx context.Context) error {
	return c.Load(ctx)
}
