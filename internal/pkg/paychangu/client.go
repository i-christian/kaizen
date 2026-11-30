package paychangu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"time"
)

const (
	maxRetries = 3
)

// isRetryable determines if we should attempt the request again
func isRetryable(statusCode int) bool {
	return statusCode == http.StatusTooManyRequests || (statusCode >= 500 && statusCode <= 599)
}

func (p *PayChangu) do(ctx context.Context, method, path string, body any, v any) error {
	var lastErr error
	var payload []byte

	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
	}

	for i := range maxRetries {
		if i > 0 {
			select {
			case <-time.After(p.calculateBackoff(i)):
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		var bodyReader io.Reader
		if payload != nil {
			bodyReader = bytes.NewReader(payload)
		}

		req, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, bodyReader)
		if err != nil {
			return err
		}

		p.setHeaders(req)
		resp, err := p.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			defer resp.Body.Close()
			return json.NewDecoder(resp.Body).Decode(v)
		}

		lastErr = p.handleError(resp)

		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()

		if !isRetryable(resp.StatusCode) {
			return lastErr
		}
	}

	return fmt.Errorf("exhausted retries: %w", lastErr)
}

// calculateBackoff implements Exponential Backoff with Jitter
func (p *PayChangu) calculateBackoff(attempt int) time.Duration {
	// Formula: (2^attempt / 2) + rand(2^attempt)
	backoff := time.Duration(1<<attempt) * time.Second
	jitter := rand.N(backoff)
	return (backoff / 2) + jitter
}

func (p *PayChangu) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+p.secretkey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
}

func (p *PayChangu) handleError(resp *http.Response) error {
	b, _ := io.ReadAll(resp.Body)
	var apiErr Error
	if err := json.Unmarshal(b, &apiErr); err == nil && apiErr.Status != "" {
		return fmt.Errorf("API Error (%d): %s", resp.StatusCode, apiErr.GetErrorMessage())
	}
	return fmt.Errorf("API Error (%d): %s", resp.StatusCode, string(b))
}
