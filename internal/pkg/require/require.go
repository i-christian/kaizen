package require

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fail is an internal helper that handles formatting the error and appending the optional user message.
// It uses t.Fatalf to immediately halt execution of the current test.
func fail(t *testing.T, failureMsg string, msgAndArgs ...any) {
	t.Helper()
	if len(msgAndArgs) == 0 {
		t.Fatalf("%s", failureMsg)
		return
	}

	var userMsg string
	if msgStr, ok := msgAndArgs[0].(string); ok {
		if len(msgAndArgs) > 1 {
			userMsg = fmt.Sprintf(msgStr, msgAndArgs[1:]...)
		} else {
			userMsg = msgStr
		}
	} else {
		userMsg = fmt.Sprint(msgAndArgs...)
	}

	t.Fatalf("%s\nMessage:  %s", failureMsg, userMsg)
}

// Equal asserts that two objects are deeply equal.
func Equal(t *testing.T, expected, actual any, msgAndArgs ...any) {
	t.Helper()
	if !reflect.DeepEqual(expected, actual) {
		fail(t, fmt.Sprintf("\nExpected: %#v\nGot:      %#v", expected, actual), msgAndArgs...)
	}
}

// NotEqual asserts that two objects are NOT deeply equal.
func NotEqual(t *testing.T, expected, actual any, msgAndArgs ...any) {
	t.Helper()
	if reflect.DeepEqual(expected, actual) {
		fail(t, fmt.Sprintf("\nDid not expect to get: %#v", actual), msgAndArgs...)
	}
}

// NoError asserts that a function returned no error.
func NoError(t *testing.T, err error, msgAndArgs ...any) {
	t.Helper()
	if err != nil {
		fail(t, fmt.Sprintf("\nExpected no error\nGot: %v", err), msgAndArgs...)
	}
}

// Error asserts that a function returned an error.
func Error(t *testing.T, err error, msgAndArgs ...any) {
	t.Helper()
	if err == nil {
		fail(t, "\nExpected an error, got nil", msgAndArgs...)
	}
}

// ErrorIs asserts that at least one of the errors in err's chain matches target.
func ErrorIs(t *testing.T, err, target error, msgAndArgs ...any) {
	t.Helper()
	if !errors.Is(err, target) {
		fail(t, fmt.Sprintf("\nExpected error: %v\nGot:            %v", target, err), msgAndArgs...)
	}
}

// ErrorAs asserts that at least one of the errors in err's chain matches target, and if so, sets target to that error value.
func ErrorAs(t *testing.T, err error, target any, msgAndArgs ...any) {
	t.Helper()
	if !errors.As(err, target) {
		fail(t, fmt.Sprintf("\nExpected error to be assignable to: %T\nGot: %v", target, err), msgAndArgs...)
	}
}

// True asserts that the specified value is true.
func True(t *testing.T, condition bool, msgAndArgs ...any) {
	t.Helper()
	if !condition {
		fail(t, "\nExpected: true\nGot:      false", msgAndArgs...)
	}
}

// False asserts that the specified value is false.
func False(t *testing.T, condition bool, msgAndArgs ...any) {
	t.Helper()
	if condition {
		fail(t, "\nExpected: false\nGot:      true", msgAndArgs...)
	}
}

// Len asserts that the specified object has specific length.
func Len(t *testing.T, obj any, length int, msgAndArgs ...any) {
	t.Helper()
	val := reflect.ValueOf(obj)
	kind := val.Kind()
	if kind == reflect.Slice || kind == reflect.Array || kind == reflect.Map || kind == reflect.String || kind == reflect.Chan {
		if val.Len() != length {
			fail(t, fmt.Sprintf("\nExpected length: %d\nGot:             %d", length, val.Len()), msgAndArgs...)
		}
	} else {
		fail(t, fmt.Sprintf("\nLen called with non-lengthable type %T", obj), msgAndArgs...)
	}
}

// Empty asserts that the specified object is empty (zero value, nil, or len == 0).
func Empty(t *testing.T, obj any, msgAndArgs ...any) {
	t.Helper()
	if obj == nil {
		return
	}
	val := reflect.ValueOf(obj)
	if !val.IsValid() {
		return
	}

	kind := val.Kind()
	if kind == reflect.Slice || kind == reflect.Array || kind == reflect.Map || kind == reflect.String || kind == reflect.Chan {
		if val.Len() > 0 {
			fail(t, fmt.Sprintf("\nExpected empty, but got length %d: %#v", val.Len(), obj), msgAndArgs...)
		}
		return
	}

	if !val.IsZero() {
		fail(t, fmt.Sprintf("\nExpected empty/zero, but got: %#v", obj), msgAndArgs...)
	}
}

// NotEmpty asserts that the specified object is NOT empty.
func NotEmpty(t *testing.T, obj any, msgAndArgs ...any) {
	t.Helper()
	if obj == nil {
		fail(t, "\nExpected not empty, got nil", msgAndArgs...)
		return
	}
	val := reflect.ValueOf(obj)
	if !val.IsValid() {
		fail(t, "\nExpected not empty, got invalid value", msgAndArgs...)
		return
	}

	kind := val.Kind()
	if kind == reflect.Slice || kind == reflect.Array || kind == reflect.Map || kind == reflect.String || kind == reflect.Chan {
		if val.Len() == 0 {
			fail(t, "\nExpected not empty, got length 0", msgAndArgs...)
		}
		return
	}

	if val.IsZero() {
		fail(t, fmt.Sprintf("\nExpected not empty, got zero value: %#v", obj), msgAndArgs...)
	}
}

// Contains asserts that the specified string, slice, or map contains the specified element/key.
func Contains(t *testing.T, s, contains any, msgAndArgs ...any) {
	t.Helper()
	sVal := reflect.ValueOf(s)
	cVal := reflect.ValueOf(contains)

	if sVal.Kind() == reflect.String && cVal.Kind() == reflect.String {
		if !strings.Contains(sVal.String(), cVal.String()) {
			fail(t, fmt.Sprintf("\nExpected %#v\nTo contain: %#v", s, contains), msgAndArgs...)
		}
		return
	}

	if sVal.Kind() == reflect.Slice || sVal.Kind() == reflect.Array {
		for i := 0; i < sVal.Len(); i++ {
			if reflect.DeepEqual(sVal.Index(i).Interface(), contains) {
				return
			}
		}
		fail(t, fmt.Sprintf("\nExpected %#v\nTo contain: %#v", s, contains), msgAndArgs...)
		return
	}

	if sVal.Kind() == reflect.Map {
		for _, k := range sVal.MapKeys() {
			if reflect.DeepEqual(k.Interface(), contains) {
				return
			}
		}
		fail(t, fmt.Sprintf("\nExpected map %#v\nTo contain key: %#v", s, contains), msgAndArgs...)
		return
	}

	fail(t, fmt.Sprintf("\nContains called with unsupported type %T", s), msgAndArgs...)
}

// NotContains asserts that the specified string, slice, or map does NOT contain the specified element/key.
func NotContains(t *testing.T, s, contains any, msgAndArgs ...any) {
	t.Helper()
	sVal := reflect.ValueOf(s)
	cVal := reflect.ValueOf(contains)

	if sVal.Kind() == reflect.String && cVal.Kind() == reflect.String {
		if strings.Contains(sVal.String(), cVal.String()) {
			fail(t, fmt.Sprintf("\nExpected %#v\nNOT to contain: %#v", s, contains), msgAndArgs...)
		}
		return
	}

	if sVal.Kind() == reflect.Slice || sVal.Kind() == reflect.Array {
		for i := 0; i < sVal.Len(); i++ {
			if reflect.DeepEqual(sVal.Index(i).Interface(), contains) {
				fail(t, fmt.Sprintf("\nExpected %#v\nNOT to contain: %#v", s, contains), msgAndArgs...)
				return
			}
		}
		return
	}

	if sVal.Kind() == reflect.Map {
		for _, k := range sVal.MapKeys() {
			if reflect.DeepEqual(k.Interface(), contains) {
				fail(t, fmt.Sprintf("\nExpected map %#v\nNOT to contain key: %#v", s, contains), msgAndArgs...)
				return
			}
		}
		return
	}

	fail(t, fmt.Sprintf("\nNotContains called with unsupported type %T", s), msgAndArgs...)
}

// WithinDuration asserts that the two times are within duration delta of each other.
func WithinDuration(t *testing.T, expected, actual time.Time, delta time.Duration, msgAndArgs ...any) {
	t.Helper()
	diff := expected.Sub(actual)
	if diff < 0 {
		diff = -diff
	}
	if diff > delta {
		fail(t, fmt.Sprintf("\nMax difference allowed: %v\nActual difference:      %v", delta, diff), msgAndArgs...)
	}
}

// Nil asserts that the specified object is nil.
func Nil(t *testing.T, obj any, msgAndArgs ...any) {
	t.Helper()
	if obj == nil {
		return
	}
	val := reflect.ValueOf(obj)
	kind := val.Kind()
	if kind == reflect.Pointer || kind == reflect.Slice || kind == reflect.Map || kind == reflect.Chan || kind == reflect.Func || kind == reflect.Interface {
		if val.IsNil() {
			return
		}
	}
	fail(t, fmt.Sprintf("\nExpected nil\nGot: %#v", obj), msgAndArgs...)
}

// NotNil asserts that the specified object is NOT nil.
func NotNil(t *testing.T, obj any, msgAndArgs ...any) {
	t.Helper()
	if obj == nil {
		fail(t, "\nExpected not nil, got nil", msgAndArgs...)
		return
	}
	val := reflect.ValueOf(obj)
	kind := val.Kind()
	if kind == reflect.Pointer || kind == reflect.Slice || kind == reflect.Map || kind == reflect.Chan || kind == reflect.Func || kind == reflect.Interface {
		if val.IsNil() {
			fail(t, "\nExpected not nil, got nil", msgAndArgs...)
		}
	}
}
