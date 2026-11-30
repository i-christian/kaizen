package paychangu

import (
	"encoding/json"
	"testing"

	"qlikrasen/internal/pkg/assert"
)

func TestError_GetErrorMessage(t *testing.T) {
	errSimple := Error{
		Status:  "error",
		Message: json.RawMessage(`"Invalid operator reference ID"`),
	}
	assert.Equal(t, "Invalid operator reference ID", errSimple.GetErrorMessage())

	errComplex := Error{
		Status:  "error",
		Message: json.RawMessage(`{"amount":["The amount field must be a string."]}`),
	}
	assert.Equal(t, `validation_error: {"amount":["The amount field must be a string."]}`, errComplex.GetErrorMessage())
}
