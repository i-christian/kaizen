package monitor

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"qlikrasen/internal/pkg/assert"
)

func TestMiddleware_IncrementsCounters(t *testing.T) {
	am := New("TestApp", "1.0.0", nil, AlertConfig{})

	am.metrics.TotalRequests.Set(0)
	am.metrics.TotalErrors.Set(0)
	am.metrics.TotalResponses.Set(0)
	am.metrics.ActiveRequests.Set(0)
	am.metrics.ProcessingTime.Set(0)
	am.metrics.StatusMap.Init()

	successHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})

	errorHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	wrappedSuccess := am.Middleware(successHandler)
	wrappedError := am.Middleware(errorHandler)

	req1 := httptest.NewRequest("GET", "/healthz", nil)
	rec1 := httptest.NewRecorder()
	wrappedSuccess.ServeHTTP(rec1, req1)
	wrappedSuccess.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))

	req2 := httptest.NewRequest("POST", "/submit", nil)
	rec2 := httptest.NewRecorder()
	wrappedError.ServeHTTP(rec2, req2)

	snap := am.Snapshot()
	assert.Equal(t, int64(3), snap.TotalRequests)
	assert.Equal(t, int64(1), snap.TotalErrors)

	assert.Equal(t, "2", am.metrics.StatusMap.Get("200").String())
	assert.Equal(t, "1", am.metrics.StatusMap.Get("500").String())
}
