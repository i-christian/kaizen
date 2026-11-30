package safego

import (
	"log/slog"
	"runtime/debug"
)

// Run executes a function in a new goroutine and recovers from any panics,
// preventing the application from crashing.
func Run(logger *slog.Logger, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if logger != nil {
					logger.Error("panic recovered in goroutine",
						"panic", r,
						"stack", string(debug.Stack()),
					)
				}
			}
		}()
		fn()
	}()
}
