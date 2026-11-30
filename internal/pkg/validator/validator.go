package validator

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const maxZipInspectBytes = 32 << 20

// ole2Magic is the standard header for legacy binary Office formats (.doc, .xls, .ppt).
var ole2Magic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// VerifyEmail checks if the email is valid
func VerifyEmail(email string) bool {
	_, err := mail.ParseAddress(email)
	return err == nil
}

// IsValidTimeFormat checks if the given timeString has the format we expect
func IsValidTimeFormat(layout string, timeString string) bool {
	_, err := time.Parse(layout, timeString)
	return err == nil
}

// Validator contains a map of validation errors
type Validator struct {
	Errors map[string]string
}

// New is a helper which creates a new validator instance with an empty errors map
func New() *Validator {
	return &Validator{Errors: make(map[string]string)}
}

// Valid returns true if the errors maps does not contain any entries
func (v *Validator) Valid() bool {
	return len(v.Errors) == 0
}

// AddError adds an error message to the map (so long as no entry already exists for the given key)
func (v *Validator) AddError(key, message string) {
	if _, exists := v.Errors[key]; !exists {
		v.Errors[key] = message
	}
}

// Check adds an error message to the map only if a validation check is not 'ok'
func (v *Validator) Check(ok bool, key, message string) {
	if !ok {
		v.AddError(key, message)
	}
}

// PermittedValue is a generic function which returns true if a specific value is in a list of permitted values
func PermittedValue[T comparable](value T, permittedValues ...T) bool {
	return slices.Contains(permittedValues, value)
}

// Unique generic function returns true if all values in a slice are unique
func Unique[T comparable](values []T) bool {
	uniqueValues := make(map[T]bool)

	for _, value := range values {
		uniqueValues[value] = true
	}

	return len(values) == len(uniqueValues)
}

// ValidateAndPrepareStream checks the file extension and refines MIME type detection
// for Office, OpenDocument, and RTF files without losing bytes from stream.
func ValidateAndPrepareStream(filename string, stream io.Reader) (fileStream io.Reader, contentType string, err error) {
	ext := strings.ToLower(filepath.Ext(filename))
	blockedExtensions := map[string]bool{
		".exe": true, ".dll": true, ".so": true, ".bat": true, ".cmd": true,
		".sh": true, ".php": true, ".pl": true, ".cgi": true, ".jar": true,
		".vbs": true, ".powershell": true, ".js": true,
	}
	if blockedExtensions[ext] {
		return nil, "", fmt.Errorf("file extension '%s' is not allowed", ext)
	}

	header := make([]byte, 512)
	n, err := io.ReadFull(stream, header)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, "", fmt.Errorf("failed to read file header: %w", err)
	}
	prefix := header[:n]

	contentType = http.DetectContentType(prefix)
	blockedMimes := map[string]bool{
		"application/x-dosexec":   true,
		"application/x-sh":        true,
		"application/x-httpd-php": true,
		"application/javascript":  true,
	}
	if blockedMimes[contentType] {
		return nil, "", fmt.Errorf("detected blocked content type: %s", contentType)
	}

	if bytes.HasPrefix(prefix, ole2Magic) {
		if mime, ok := detectOLE2MimeType(ext); ok {
			contentType = mime
		}
		return io.MultiReader(bytes.NewReader(prefix), stream), contentType, nil
	}

	if bytes.HasPrefix(bytes.TrimSpace(prefix), []byte(`{\rtf`)) || ext == ".rtf" {
		if bytes.HasPrefix(bytes.TrimSpace(prefix), []byte(`{\rtf`)) {
			contentType = "application/rtf"
		}
		return io.MultiReader(bytes.NewReader(prefix), stream), contentType, nil
	}

	if contentType == "application/zip" {
		rest, readErr := io.ReadAll(io.LimitReader(stream, maxZipInspectBytes))
		if readErr != nil {
			return nil, "", fmt.Errorf("failed to inspect archive: %w", readErr)
		}

		combinedPrefix := append(append([]byte(nil), prefix...), rest...)
		if detectedMIME, ok := detectArchiveDocumentMimeType(combinedPrefix, ext); ok {
			contentType = detectedMIME
		}

		return io.MultiReader(bytes.NewReader(combinedPrefix), stream), contentType, nil
	}

	return io.MultiReader(bytes.NewReader(prefix), stream), contentType, nil
}

func detectOLE2MimeType(ext string) (string, bool) {
	switch ext {
	case ".doc":
		return "application/msword", true
	case ".xls":
		return "application/vnd.ms-excel", true
	case ".ppt":
		return "application/vnd.ms-powerpoint", true
	default:
		return "application/x-ole-storage", true
	}
}

func detectArchiveDocumentMimeType(data []byte, ext string) (string, bool) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", false
	}

	var hasWord, hasExcel, hasPPT, hasODF bool
	for _, f := range zr.File {
		name := strings.ToLower(filepath.ToSlash(f.Name))
		switch {
		case strings.HasPrefix(name, "word/"):
			hasWord = true
		case strings.HasPrefix(name, "xl/"):
			hasExcel = true
		case strings.HasPrefix(name, "ppt/"):
			hasPPT = true
		case name == "meta-inf/manifest.xml" || name == "content.xml":
			hasODF = true
		}
	}

	switch {
	case hasWord || ext == ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", true
	case hasExcel || ext == ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", true
	case hasPPT || ext == ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation", true
	case ext == ".odt" || (hasODF && ext == ""):
		return "application/vnd.oasis.opendocument.text", true
	case ext == ".ods":
		return "application/vnd.oasis.opendocument.spreadsheet", true
	case ext == ".odp":
		return "application/vnd.oasis.opendocument.presentation", true
	default:
		return "", false
	}
}
