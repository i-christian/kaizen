package paychangu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qlikrasen/internal/pkg/assert"
)

func TestGetMobileMoneyOperators_CachingAndSingleflight(t *testing.T) {
	var callCount atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		time.Sleep(50 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"status": "success",
			"message": "Operators retrieved",
			"data": [{"id": 1, "name": "Airtel", "ref_id": "airtel_id", "short_code": "01"}]
		}`))
	}))
	defer server.Close()

	p := NewPayChangu("sec_key")
	p.baseURL = server.URL

	const concurrentWorkers = 5
	var wg sync.WaitGroup
	wg.Add(concurrentWorkers)

	for range concurrentWorkers {
		go func() {
			defer wg.Done()
			ops, err := p.GetMobileMoneyOperators(context.Background())
			assert.NoError(t, err)
			assert.Len(t, ops, 1)
			assert.Equal(t, "Airtel", ops[0].Name)
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(1), callCount.Load())

	ops, err := p.GetMobileMoneyOperators(context.Background())
	assert.NoError(t, err)
	assert.Len(t, ops, 1)
	assert.Equal(t, int32(1), callCount.Load())
}

func TestGetMobileMoneyOperators_StaleFallbackOnError(t *testing.T) {
	p := NewPayChangu("sec_key")
	p.operatorsCache = []MobileMoneyOperator{{ID: 99, Name: "StaleTNM"}}
	p.operatorsExpiry = time.Now().Add(-1 * time.Hour)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	p.baseURL = server.URL

	ops, err := p.GetMobileMoneyOperators(context.Background())
	assert.NoError(t, err)
	assert.Len(t, ops, 1)
	assert.Equal(t, "StaleTNM", ops[0].Name)
}
