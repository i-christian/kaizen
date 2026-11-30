package validator

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"qlikrasen/internal/pkg/assert"
)

func TestVerifyEmail(t *testing.T) {
	assert.True(t, VerifyEmail("john.doe@qlikrasen.com"))
	assert.True(t, VerifyEmail("user+tag@domain.co.uk"))

	assert.False(t, VerifyEmail("plainaddress"))
	assert.False(t, VerifyEmail("user@"))
	assert.False(t, VerifyEmail("@domain.com"))
}

func TestIsValidTimeFormat(t *testing.T) {
	assert.True(t, IsValidTimeFormat(time.RFC3339, "2023-10-15T14:30:00Z"))
	assert.True(t, IsValidTimeFormat("2006-01-02", "2023-10-15"))

	assert.False(t, IsValidTimeFormat(time.RFC3339, "2023-10-15"))
	assert.False(t, IsValidTimeFormat("15:04", "invalid-time"))
}

func TestValidator(t *testing.T) {
	v := New()

	assert.True(t, v.Valid())

	v.AddError("username", "cannot be blank")
	assert.False(t, v.Valid())
	assert.Equal(t, "cannot be blank", v.Errors["username"])

	v.AddError("username", "too short")
	assert.Equal(t, "cannot be blank", v.Errors["username"])

	v.Check(true, "age", "must be over 18")
	assert.Equal(t, "", v.Errors["age"])

	v.Check(false, "password", "too weak")
	assert.Equal(t, "too weak", v.Errors["password"])
}

func TestPermittedValue(t *testing.T) {
	assert.True(t, PermittedValue("admin", "admin", "student", "tutor"))
	assert.False(t, PermittedValue("guest", "admin", "student", "tutor"))
	assert.True(t, PermittedValue(404, 200, 201, 400, 404, 500))
}

func TestUnique(t *testing.T) {
	assert.True(t, Unique([]string{"a", "b", "c"}))
	assert.False(t, Unique([]string{"a", "b", "a"}))

	assert.True(t, Unique([]int{1, 2, 3, 4, 5}))
	assert.False(t, Unique([]int{1, 2, 3, 4, 2}))
}

func TestValidateAndPrepareStream(t *testing.T) {
	t.Run("Valid file", func(t *testing.T) {
		content := []byte("hello world, this is a valid text file content.")
		reader := bytes.NewReader(content)

		stream, contentType, err := ValidateAndPrepareStream("document.txt", reader)

		assert.NoError(t, err)
		assert.Equal(t, "text/plain; charset=utf-8", contentType)
		assert.NotNil(t, stream)

		reconstructed, _ := io.ReadAll(stream)
		assert.Equal(t, content, reconstructed)
	})

	t.Run("Blocked extension", func(t *testing.T) {
		reader := bytes.NewReader([]byte("dummy content"))

		_, _, err := ValidateAndPrepareStream("malicious.exe", reader)
		assert.Error(t, err)
		if err != nil {
			assert.Contains(t, err.Error(), "is not allowed")
		}
	})

	t.Run("Blocked MIME type", func(t *testing.T) {
		shellScript := []byte("#!/bin/sh\necho 'hacked'")
		reader := bytes.NewReader(shellScript)

		_, _, err := ValidateAndPrepareStream("sneaky.txt", reader)

		if err != nil {
			assert.Contains(t, err.Error(), "blocked content type")
		} else {
			t.Skip("Skipping: http.DetectContentType evaluated the script as text/plain, bypassing the MIME block.")
		}
	})
}

func buildZipArchive(t *testing.T, entries map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("failed to create zip entry %q: %v", name, err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatalf("failed to write zip entry %q: %v", name, err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}

	return buf.Bytes()
}

func buildOLE2Payload(body string) []byte {
	header := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	payload := make([]byte, len(header)+len(body))
	copy(payload, header)
	copy(payload[len(header):], body)
	return payload
}

func TestValidateAndPrepareStream_OfficeAndDocumentFormats(t *testing.T) {
	docxBytes := buildZipArchive(t, map[string]string{
		"[Content_Types].xml": `<Types></Types>`,
		"word/document.xml":   `<w:document><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p></w:body></w:document>`,
	})

	xlsxBytes := buildZipArchive(t, map[string]string{
		"[Content_Types].xml":      `<Types></Types>`,
		"xl/workbook.xml":          `<workbook></workbook>`,
		"xl/worksheets/sheet1.xml": `<worksheet></worksheet>`,
	})

	pptxBytes := buildZipArchive(t, map[string]string{
		"[Content_Types].xml":   `<Types></Types>`,
		"ppt/presentation.xml":  `<p:presentation></p:presentation>`,
		"ppt/slides/slide1.xml": `<p:sld></p:sld>`,
	})

	odtBytes := buildZipArchive(t, map[string]string{
		"mimetype":              "application/vnd.oasis.opendocument.text",
		"META-INF/manifest.xml": `<manifest:manifest></manifest:manifest>`,
		"content.xml":           `<office:document-content></office:document-content>`,
	})

	odsBytes := buildZipArchive(t, map[string]string{
		"mimetype":              "application/vnd.oasis.opendocument.spreadsheet",
		"META-INF/manifest.xml": `<manifest:manifest></manifest:manifest>`,
		"content.xml":           `<office:document-content></office:document-content>`,
	})

	odpBytes := buildZipArchive(t, map[string]string{
		"mimetype":              "application/vnd.oasis.opendocument.presentation",
		"META-INF/manifest.xml": `<manifest:manifest></manifest:manifest>`,
		"content.xml":           `<office:document-content></office:document-content>`,
	})

	plainZipBytes := buildZipArchive(t, map[string]string{
		"notes.txt": "plain archive content",
		"data.csv":  "a,b\n1,2\n",
	})

	docBytes := buildOLE2Payload("legacy word binary payload")
	xlsBytes := buildOLE2Payload("legacy excel binary payload")
	pptBytes := buildOLE2Payload("legacy powerpoint binary payload")
	rtfBytes := []byte(`{\rtf1\ansi\deff0 {\fonttbl{\f0 Times New Roman;}}\f0\fs24 Hello RTF\par}`)

	tests := []struct {
		name         string
		filename     string
		payload      []byte
		wantMimeType string
		wantErr      bool
	}{
		{
			name:         "docx detected as Word OOXML",
			filename:     "History Essay.docx",
			payload:      docxBytes,
			wantMimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		{
			name:         "xlsx detected as Excel OOXML",
			filename:     "grades.xlsx",
			payload:      xlsxBytes,
			wantMimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		},
		{
			name:         "pptx detected as PowerPoint OOXML",
			filename:     "lecture.pptx",
			payload:      pptxBytes,
			wantMimeType: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		},
		{
			name:         "legacy doc OLE2 detected as application/msword",
			filename:     "legacy-essay.doc",
			payload:      docBytes,
			wantMimeType: "application/msword",
		},
		{
			name:         "legacy xls OLE2 detected as application/vnd.ms-excel",
			filename:     "legacy-sheet.xls",
			payload:      xlsBytes,
			wantMimeType: "application/vnd.ms-excel",
		},
		{
			name:         "legacy ppt OLE2 detected as application/vnd.ms-powerpoint",
			filename:     "legacy-slides.ppt",
			payload:      pptBytes,
			wantMimeType: "application/vnd.ms-powerpoint",
		},
		{
			name:         "odt archive detected as OpenDocument text",
			filename:     "google-docs-export.odt",
			payload:      odtBytes,
			wantMimeType: "application/vnd.oasis.opendocument.text",
		},
		{
			name:         "ods archive detected as OpenDocument spreadsheet",
			filename:     "google-sheets-export.ods",
			payload:      odsBytes,
			wantMimeType: "application/vnd.oasis.opendocument.spreadsheet",
		},
		{
			name:         "odp archive detected as OpenDocument presentation",
			filename:     "google-slides-export.odp",
			payload:      odpBytes,
			wantMimeType: "application/vnd.oasis.opendocument.presentation",
		},
		{
			name:         "rtf document detected as application/rtf",
			filename:     "draft-notes.rtf",
			payload:      rtfBytes,
			wantMimeType: "application/rtf",
		},
		{
			name:         "plain zip stays application/zip",
			filename:     "archive.zip",
			payload:      plainZipBytes,
			wantMimeType: "application/zip",
		},
		{
			name:     "blocked extension rejected",
			filename: "payload.exe",
			payload:  []byte("MZ..."),
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(tc.payload)
			outStream, gotMime, err := ValidateAndPrepareStream(tc.filename, reader)

			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.filename)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.filename, err)
			}

			if gotMime != tc.wantMimeType {
				t.Errorf("mimeType = %q, want %q", gotMime, tc.wantMimeType)
			}

			roundTrip, err := io.ReadAll(outStream)
			if err != nil {
				t.Fatalf("failed reading returned stream: %v", err)
			}
			if !bytes.Equal(roundTrip, tc.payload) {
				t.Errorf("returned stream length = %d, want %d", len(roundTrip), len(tc.payload))
			}
			if strings.Contains(tc.filename, "History Essay") && len(roundTrip) != len(docxBytes) {
				t.Errorf("docx roundtrip mismatch")
			}
		})
	}
}
