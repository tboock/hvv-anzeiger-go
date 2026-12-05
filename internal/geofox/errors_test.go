package geofox

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestKindString(t *testing.T) {
	tests := []struct {
		kind Kind
		want string
	}{
		{kind: KindTechnical, want: "technical"},
		{kind: KindValidation, want: "validation"},
		{kind: KindTemporary, want: "temporary"},
		{kind: KindCredentials, want: "credentials"},
		{kind: KindRateLimit, want: "rate_limit"},
		{kind: Kind(42), want: "Kind(42)"},
	}
	for _, test := range tests {
		if got := test.kind.String(); got != test.want {
			t.Errorf("Kind(%d).String() = %q, want %q", int(test.kind), got, test.want)
		}
	}
}

func TestErrorDescribesItselfForLogs(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{
			name: "zero value",
			err:  &Error{},
			want: "geofox technical error",
		},
		{
			name: "rejected request",
			err: &Error{
				Kind:       KindValidation,
				HTTPStatus: 400,
				RetryAfter: 90 * time.Second,
				ReturnCode: "START_NOT_FOUND",
				TraceID:    "trace-1",
				message:    "Haltestelle wurde nicht gefunden.",
				detail:     "Geofox rejected the request",
			},
			want: `geofox validation error: Geofox rejected the request, HTTP 400, return code "START_NOT_FOUND", retry after 1m30s, trace trace-1`,
		},
		{
			name: "transport failure",
			err:  &Error{Kind: KindTemporary, detail: "Geofox is unreachable", cause: context.DeadlineExceeded},
			want: "geofox temporary error: Geofox is unreachable: context deadline exceeded",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.err.Error(); got != test.want {
				t.Errorf("Error() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestErrorExposesItsCause(t *testing.T) {
	err := error(&Error{Kind: KindTemporary, cause: context.Canceled})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(%v, context.Canceled) = false, want true", err)
	}
	if got := errors.Unwrap(&Error{}); got != nil {
		t.Errorf("errors.Unwrap(&Error{}) = %v, want nil", got)
	}
}

func TestRetryAfter(t *testing.T) {
	var table struct {
		Now   string `json:"now"`
		Cases []struct {
			Value string `json:"value"`
			Want  int    `json:"want"`
		} `json:"cases"`
	}
	readTestdata(t, "retry_after.json", &table)
	now := mustParseTime(t, table.Now)
	for _, c := range table.Cases {
		if got := int(retryAfter(c.Value, now).Seconds()); got != c.Want {
			t.Errorf("retryAfter(%q, %s) = %d s, want %d s", c.Value, table.Now, got, c.Want)
		}
	}
}

func TestRetryAfterBeyondTheRangeOfIntegers(t *testing.T) {
	now := time.Date(2026, 7, 27, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		value string
		want  time.Duration
	}{
		{value: "99999999999999999999999", want: time.Hour},
		{value: "-99999999999999999999999", want: 0},
		{value: "Mon, 27 Jul 2026 12:00:00 +0200", want: 0},
		{value: "Mon, 27 Jul 2026 12:00:07 +0200", want: 7 * time.Second},
	}
	for _, test := range tests {
		if got := retryAfter(test.value, now); got != test.want {
			t.Errorf("retryAfter(%q) = %v, want %v", test.value, got, test.want)
		}
	}
}

// A failure is the comparable form of an *Error, in the shape of the files of
// testdata.
type failure struct {
	Message           string `json:"message"`
	Kind              string `json:"kind"`
	HTTPStatus        int    `json:"http_status"`
	ReturnCode        string `json:"return_code"`
	RetryAfterSeconds int    `json:"retry_after_seconds"`
}

// failureOf describes err in the shape of the files of testdata. An error that is
// not an *Error is described by its type and text in angle brackets, which
// never equals a real message.
func failureOf(err error) *failure {
	if err == nil {
		return nil
	}
	var e *Error
	if !errors.As(err, &e) {
		return &failure{Message: fmt.Sprintf("<%T: %v>", err, err)}
	}
	return &failure{
		Message:           e.UserMessage(),
		Kind:              e.Kind.String(),
		HTTPStatus:        e.HTTPStatus,
		ReturnCode:        e.ReturnCode,
		RetryAfterSeconds: int(e.RetryAfter / time.Second),
	}
}
