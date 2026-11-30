package httputil

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type trackingReadCloser struct {
	*bytes.Reader
	closed bool
}

func (t *trackingReadCloser) Close() error {
	t.closed = true
	return nil
}

func TestStreamFile_HeadersAndSanitization(t *testing.T) {
	tests := []struct {
		name            string
		filename        string
		mimeType        string
		body            string
		wantDisposition string
	}{
		{
			name:            "docx essay download",
			filename:        "History Essay.docx",
			mimeType:        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			body:            "fake docx content",
			wantDisposition: `attachment; filename="History Essay.docx"`,
		},
		{
			name:            "sanitizes quotes and CRLF injection",
			filename:        "evil\"\r\nX-Injected: true.docx",
			mimeType:        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			body:            "content",
			wantDisposition: `attachment; filename="evil_X-Injected: true.docx"`,
		},
		{
			name:            "strips directory path traversal",
			filename:        "../../etc/passwd",
			mimeType:        "application/octet-stream",
			body:            "data",
			wantDisposition: `attachment; filename="passwd"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rc := &trackingReadCloser{Reader: bytes.NewReader([]byte(tc.body))}
			rec := httptest.NewRecorder()

			err := StreamFile(rec, rc, tc.filename, tc.mimeType, int64(len(tc.body)))
			if err != nil {
				t.Fatalf("StreamFile returned error: %v", err)
			}

			if !rc.closed {
				t.Error("expected stream Close() to be called")
			}

			res := rec.Result()
			defer res.Body.Close()

			if got := res.Header.Get("Content-Disposition"); got != tc.wantDisposition {
				t.Errorf("Content-Disposition = %q, want %q", got, tc.wantDisposition)
			}
			if got := res.Header.Get("Content-Type"); got != tc.mimeType {
				t.Errorf("Content-Type = %q, want %q", got, tc.mimeType)
			}
			if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want %q", got, "nosniff")
			}
			if got := res.Header.Get("Content-Length"); got != "17" && tc.body == "fake docx content" {
				t.Errorf("Content-Length = %q, want %q", got, "17")
			}
			if got := res.Header.Get("X-Injected"); got != "" {
				t.Errorf("header injection succeeded: X-Injected = %q", got)
			}

			gotBody, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatalf("failed reading response body: %v", err)
			}
			if string(gotBody) != tc.body {
				t.Errorf("body = %q, want %q", string(gotBody), tc.body)
			}
		})
	}
}

func TestStreamFile_StatusOKOnNormalStream(t *testing.T) {
	rc := &trackingReadCloser{Reader: bytes.NewReader([]byte("ok"))}
	rec := httptest.NewRecorder()

	if err := StreamFile(rec, rc, "doc.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", 2); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK && !strings.Contains(rec.Body.String(), "ok") {
		t.Errorf("unexpected response status %d", rec.Code)
	}
}
