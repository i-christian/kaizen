package httputil

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/validator"
)

// ExtractFileStream reads a multipart form stream, finds the specified file field,
// and returns a validated io.Reader, filename, and content type without loading
// the entire file into memory.
func ExtractFileStream(w http.ResponseWriter, r *http.Request, maxSize int64, fieldName string) (io.Reader, string, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSize)

	reader, err := r.MultipartReader()
	if err != nil {
		return nil, "", "", fmt.Errorf("malformed multipart request: %w", err)
	}

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", "", fmt.Errorf("error reading multipart body: %w", err)
		}

		if part.FormName() == fieldName {
			filename := part.FileName()
			if filename == "" {
				return nil, "", "", errors.New("filename is missing")
			}

			fileStream, contentType, err := validator.ValidateAndPrepareStream(filename, part)
			if err != nil {
				return nil, "", "", fmt.Errorf("validation failed: %w", err)
			}

			return fileStream, filename, contentType, nil
		}
	}

	return nil, "", "", errutil.ErrMissingFileField
}

func sanitizeDownloadFilename(name string) string {
	cleaned := filepath.Base(strings.NewReplacer("\\", "/", "\r", "", "\n", "").Replace(name))
	cleaned = strings.NewReplacer("\"", "_", "'", "_").Replace(cleaned)
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return "download"
	}
	return cleaned
}

// StreamFile sets necessary headers and streams an io.ReadCloser to the http.ResponseWriter.
// It automatically closes the stream before returning.
func StreamFile(w http.ResponseWriter, stream io.ReadCloser, filename, mimeType string, size int64) error {
	defer stream.Close()

	safeName := sanitizeDownloadFilename(filename)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if _, err := io.Copy(w, stream); err != nil {
		return fmt.Errorf("failed to stream file content: %w", err)
	}

	return nil
}
