package middlewares_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"qlikrasen/internal/middlewares"
	"qlikrasen/internal/pkg/assert"
)

func TestRateLimit(t *testing.T) {
	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("success"))
	})

	makeReq := func(ip string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("X-Forwarded-For", ip)
		req.Header.Set("X-Real-IP", ip)
		return req
	}

	t.Run("Disabled Limiter Allows Infinite Requests", func(t *testing.T) {
		handler := middlewares.RateLimit(1, 1, false)(nextHandler)

		for range 10 {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, makeReq("192.168.1.1"))

			assert.Equal(t, http.StatusOK, rec.Code)
		}
	})

	t.Run("Enabled Limiter Blocks After Burst", func(t *testing.T) {
		handler := middlewares.RateLimit(1, 3, true)(nextHandler)
		ip := "192.168.1.2"

		for i := range 3 {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, makeReq(ip))
			assert.Equal(t, http.StatusOK, rec.Code, fmt.Sprintf("Request %d within burst should succeed", i+1))
		}

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, makeReq(ip))

		assert.Equal(t, http.StatusTooManyRequests, rec.Code, "Request exceeding burst should be blocked")
	})

	t.Run("Rate Limits Are Isolated Per IP", func(t *testing.T) {
		handler := middlewares.RateLimit(1, 2, true)(nextHandler)
		ipOne := "10.0.0.1"
		ipTwo := "10.0.0.2"

		for range 2 {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, makeReq(ipOne))
			assert.Equal(t, http.StatusOK, rec.Code)
		}

		recOne := httptest.NewRecorder()
		handler.ServeHTTP(recOne, makeReq(ipOne))
		assert.Equal(t, http.StatusTooManyRequests, recOne.Code)

		recTwo := httptest.NewRecorder()
		handler.ServeHTTP(recTwo, makeReq(ipTwo))
		assert.Equal(t, http.StatusOK, recTwo.Code, "Different IP should have its own rate limit bucket")
	})
}
