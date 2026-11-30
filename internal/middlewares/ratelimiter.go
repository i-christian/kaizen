// Package middlewares defines custom middleware functions used by this application
package middlewares

import (
	"net/http"
	"sync"
	"time"

	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"

	"golang.org/x/time/rate"
)

// Limiter is a config struct for rate limit middleware
type Limiter struct {
	Rps     float64
	Burst   int
	Enabled bool
}

// RateLimit middleware sets the Ip-based request rate limits
func RateLimit(rps float64, burst int, enabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		type client struct {
			limiter  *rate.Limiter
			lastSeen time.Time
		}

		var (
			mu      sync.Mutex
			clients = make(map[string]*client)
		)

		go func() {
			for {
				time.Sleep(time.Minute)
				mu.Lock()

				for ip, client := range clients {
					if time.Since(client.lastSeen) > 3*time.Minute {
						delete(clients, ip)
					}
				}

				mu.Unlock()
			}
		}()

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if enabled {
				ip, _ := securityutils.GetIPAddress(r)

				mu.Lock()

				if _, found := clients[ip]; !found {
					clients[ip] = &client{limiter: rate.NewLimiter(rate.Limit(rps), burst)}
				}

				clients[ip].lastSeen = time.Now()

				if !clients[ip].limiter.Allow() {
					mu.Unlock()
					errutil.RateLimitExcededResponse(w)
					return
				}

				mu.Unlock()
			}

			next.ServeHTTP(w, r)
		})
	}
}
