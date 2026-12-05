package geofox

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

// A Kind classifies an [Error] by what the caller can do about it.
type Kind int

const (
	// KindTechnical is an unexpected failure, such as a malformed response.
	KindTechnical Kind = iota
	// KindValidation means Geofox rejected the request content, for example
	// an unknown station.
	KindValidation
	// KindTemporary means the request may succeed if repeated later.
	KindTemporary
	// KindCredentials means the Geofox credentials are missing or refused.
	KindCredentials
	// KindRateLimit means Geofox, or the local [Gate], postpones requests.
	KindRateLimit
)

// String returns the lower-case name of k, such as "rate_limit".
func (k Kind) String() string {
	switch k {
	case KindTechnical:
		return "technical"
	case KindValidation:
		return "validation"
	case KindTemporary:
		return "temporary"
	case KindCredentials:
		return "credentials"
	case KindRateLimit:
		return "rate_limit"
	}
	return "Kind(" + strconv.Itoa(int(k)) + ")"
}

// An Error is a failed Geofox request. All methods of [Client] report
// failures of the service or of the exchange with it as *Error.
type Error struct {
	Kind Kind
	// HTTPStatus is the status Geofox answered with. For failures detected
	// before a request was sent it is the status that describes them best:
	// 401 for missing credentials and 429 for a postponed request. Otherwise
	// it is zero.
	HTTPStatus int
	// RetryAfter is how long to wait before the next attempt, or zero if
	// neither Geofox nor the gate asked for a pause. It never exceeds one hour.
	RetryAfter time.Duration
	// ReturnCode is the GTI returnCode of a rejected request, if any.
	ReturnCode string
	// TraceID is the X-TraceId sent with the request, for support requests.
	TraceID string

	message string // German, safe to show to users
	detail  string // English, for logs
	cause   error
}

// Error describes the failure for logs. It does not contain credentials.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("geofox ")
	b.WriteString(e.Kind.String())
	b.WriteString(" error")
	if e.detail != "" {
		b.WriteString(": ")
		b.WriteString(e.detail)
	}
	if e.HTTPStatus != 0 {
		fmt.Fprintf(&b, ", HTTP %d", e.HTTPStatus)
	}
	if e.ReturnCode != "" {
		fmt.Fprintf(&b, ", return code %q", e.ReturnCode)
	}
	if e.RetryAfter > 0 {
		fmt.Fprintf(&b, ", retry after %s", e.RetryAfter)
	}
	if e.TraceID != "" {
		fmt.Fprintf(&b, ", trace %s", e.TraceID)
	}
	if e.cause != nil {
		fmt.Fprintf(&b, ": %v", e.cause)
	}
	return b.String()
}

// UserMessage returns a German description that is safe to display. Text
// that originates from Geofox is sanitized and never includes developer
// details of the service.
func (e *Error) UserMessage() string {
	return e.message
}

// Unwrap returns the underlying transport, context or file error, if any, so
// that callers can test for conditions like [context.Canceled].
func (e *Error) Unwrap() error {
	return e.cause
}

const (
	messageUnreachable = "Geofox ist aktuell nicht erreichbar."
	messageGateBlocked = "Geofox-Anfrage derzeit nicht möglich."
)

// returnCodeError translates a GTI returnCode other than OK.
func returnCodeError(returnCode, errorText string) *Error {
	if returnCode == "" {
		returnCode = "UNKNOWN"
	}
	code := safeText(returnCode, 80)
	e := &Error{Kind: KindValidation, ReturnCode: code, detail: "Geofox rejected the request"}
	switch code {
	case "ERROR_TEXT":
		if errorText == "" {
			errorText = "Geofox meldet einen Fehler"
		}
		e.message = safeText(errorText, 160)
	case "ERROR_CN_TOO_MANY":
		e.message = "Zu viele Treffer – bitte genauer eingeben."
	case "ERROR_COMM":
		e.Kind = KindTemporary
		e.message = messageUnreachable
	case "START_NOT_FOUND":
		e.message = "Haltestelle wurde nicht gefunden."
	case "DEST_NOT_FOUND":
		e.message = "Zielstation wurde nicht gefunden."
	case "VIA_NOT_FOUND":
		e.message = "Zwischenhaltestelle wurde nicht gefunden."
	case "FORCED_START_NOT_FOUND":
		e.message = "Haltestelle wurde nicht eindeutig gefunden."
	case "FORCED_DEST_NOT_FOUND":
		e.message = "Zielstation wurde nicht eindeutig gefunden."
	default:
		e.Kind = KindTechnical
		e.message = "Geofox meldet einen unbekannten Fehler."
	}
	return e
}

// maxRetryAfter bounds how long a Retry-After header can postpone requests.
const maxRetryAfter = time.Hour

// retryAfter interprets a Retry-After header value, which holds either a
// number of seconds or a date. It returns zero if the value is absent,
// malformed or not in the future, and at most maxRetryAfter.
func retryAfter(value string, now time.Time) time.Duration {
	value = trimSpace(value)
	var wait time.Duration
	seconds, err := strconv.ParseInt(value, 10, 64)
	switch {
	case err == nil && seconds > int64(maxRetryAfter/time.Second),
		errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(value, "-"):
		return maxRetryAfter
	case err == nil:
		wait = time.Duration(seconds) * time.Second
	default:
		at, ok := parseHTTPDate(value)
		if !ok {
			return 0
		}
		seconds := math.Ceil(at.Sub(now).Seconds())
		wait = time.Duration(seconds) * time.Second
	}
	if wait <= 0 {
		return 0
	}
	return min(wait, maxRetryAfter)
}

// parseHTTPDate accepts the date formats of HTTP and of internet mail. A date
// without a zone is taken as UTC.
func parseHTTPDate(value string) (time.Time, bool) {
	if at, err := http.ParseTime(value); err == nil {
		return at, true
	}
	if at, err := mail.ParseDate(value); err == nil {
		return at, true
	}
	for _, layout := range []string{"Mon, 02 Jan 2006 15:04:05", "02 Jan 2006 15:04:05"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}
