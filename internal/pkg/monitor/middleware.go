package monitor

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"
)

type metricsResponseWriter struct {
	http.ResponseWriter
	statusCode int
	written    bool
}

func (mw *metricsResponseWriter) WriteHeader(statusCode int) {
	if !mw.written {
		mw.statusCode = statusCode
		mw.ResponseWriter.WriteHeader(statusCode)
		mw.written = true
	}
}

func (mw *metricsResponseWriter) Write(b []byte) (int, error) {
	if !mw.written {
		mw.WriteHeader(http.StatusOK)
	}
	return mw.ResponseWriter.Write(b)
}

func (mw *metricsResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := mw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("underlying ResponseWriter does not support hijacking")
	}
	return hijacker.Hijack()
}

// Middleware automatically tracks the number of successful responses and request latency.
func (am *AppMonitor) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()

		am.metrics.TotalRequests.Add(1)
		am.metrics.ActiveRequests.Add(1)
		defer am.metrics.ActiveRequests.Add(-1)

		mw := &metricsResponseWriter{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		next.ServeHTTP(mw, r)

		am.metrics.TotalResponses.Add(1)
		am.metrics.StatusMap.Add(strconv.Itoa(mw.statusCode), 1)

		if mw.statusCode >= 500 {
			am.metrics.TotalErrors.Add(1)
		}

		duration := time.Since(start).Microseconds()
		am.metrics.ProcessingTime.Add(duration)
	})
}
