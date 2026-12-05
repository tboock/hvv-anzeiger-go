// Package geofox is a client for the Geofox Thin Interface (GTI), the
// timetable service behind the Hamburg public transport association.
//
// A [Client] looks up stations, loads the line catalog and lists departures.
// Every request is signed with the application's credentials and passes a
// [Gate], which keeps the request rate within the limits Geofox asks for.
//
// Failures of the service or of the exchange with it are reported as
// [*Error]. Its Kind tells callers whether to retry, to wait or to ask the
// user, and its UserMessage is a German text that is safe to display.
package geofox

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxResponseBytes bounds an ordinary response after decompression.
	maxResponseBytes = 1 << 20
	// maxCatalogResponseBytes bounds the listLines response, which holds
	// every line with every station sequence and is far larger.
	maxCatalogResponseBytes = 16 << 20

	defaultVersion = 63
	defaultTimeout = 8 * time.Second
	userAgent      = "hvv-anzeiger/0.1"
	zoneName       = "Europe/Berlin"
)

// Credentials identify the application to Geofox.
type Credentials struct {
	User     string
	Password string
}

// Options configure a [Client].
type Options struct {
	// BaseURL is the HTTPS address of the GTI, such as
	// "https://gti.geofox.de/gti/public". It must use port 443 and carry
	// neither user information nor a query.
	BaseURL string
	// Version is the GTI protocol version. Zero means 63.
	Version int
	// Timeout is the longest the client waits without progress: for the
	// response to begin and between two parts of its body. Zero means eight
	// seconds. To bound a request as a whole, pass a context with a deadline.
	Timeout     time.Duration
	Credentials Credentials
	// HTTPClient sends the requests. Nil means a client with the default
	// transport. Redirects are never followed, whatever the client says.
	HTTPClient *http.Client
	// Gate paces the requests and is required. All clients of a process
	// should share one gate.
	Gate *Gate
	// Location is the time zone of the timetable. Nil means Europe/Berlin,
	// which requires time zone data on the system or in the binary.
	Location *time.Location
	// Logger receives warnings about response entries that are skipped.
	// Nil discards them.
	Logger *slog.Logger
}

// A Client sends signed requests to Geofox. It is safe for concurrent use;
// its requests are sent one at a time, as the [Gate] demands.
type Client struct {
	baseURL string
	user    string
	key     []byte
	version int
	timeout time.Duration
	http    http.Client
	gate    *Gate
	zone    *time.Location
	log     *slog.Logger
}

// NewClient returns a client for the service at opts.BaseURL.
//
// It returns an [*Error] of [KindCredentials] if the credentials are
// incomplete and one of [KindTechnical] if the base URL is not acceptable.
func NewClient(opts Options) (*Client, error) {
	if opts.Credentials.User == "" || opts.Credentials.Password == "" {
		return nil, &Error{
			Kind:       KindCredentials,
			HTTPStatus: http.StatusUnauthorized,
			message:    "GEOFOX_USER und GEOFOX_PASSWORD müssen gesetzt sein",
			detail:     "credentials are not configured",
		}
	}
	baseURL, err := httpsBaseURL(opts.BaseURL)
	if err != nil {
		return nil, err
	}
	if opts.Gate == nil {
		return nil, errors.New("geofox: Options.Gate is required")
	}
	c := &Client{
		baseURL: baseURL,
		user:    opts.Credentials.User,
		key:     []byte(opts.Credentials.Password),
		version: opts.Version,
		timeout: opts.Timeout,
		gate:    opts.Gate,
		zone:    opts.Location,
		log:     opts.Logger,
	}
	if c.version == 0 {
		c.version = defaultVersion
	}
	if c.timeout <= 0 {
		c.timeout = defaultTimeout
	}
	if opts.HTTPClient != nil {
		c.http = *opts.HTTPClient
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if c.zone == nil {
		zone, err := time.LoadLocation(zoneName)
		if err != nil {
			return nil, fmt.Errorf("load time zone %s: %w", zoneName, err)
		}
		c.zone = zone
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	return c, nil
}

// httpsBaseURL returns value without trailing slashes if it is an HTTPS URL
// that is safe to send credentials to.
func httpsBaseURL(value string) (string, error) {
	baseURL := strings.TrimRight(value, "/")
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", &Error{message: "Geofox-Basis-URL ist ungültig", detail: "base URL does not parse"}
	}
	port := parsed.Port()
	if n, err := strconv.Atoi(port); err == nil && n == 443 {
		port = ""
	}
	if parsed.Scheme != "https" || parsed.Hostname() == "" || port != "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", &Error{
			message: "Geofox-Basis-URL muss eine sichere HTTPS-URL sein",
			detail:  "base URL is not a plain HTTPS URL on port 443",
		}
	}
	return baseURL, nil
}

var (
	errResponseTooLarge = errors.New("response exceeds the size limit")
	errInvalidUTF8      = errors.New("response is not valid UTF-8")
	errNotObject        = errors.New("response is not a JSON object")
	errIdle             = errors.New("no data within the timeout")
)

// exchange sends one signed request and passes the body of a successful
// response to consume. The gate is held until consume returns, so requests
// never overlap. limit bounds the decompressed body.
//
// An error from consume that is not an *Error marks the response as invalid.
func (c *Client) exchange(ctx context.Context, method string, payload any, limit int64, consume func(io.Reader) error) error {
	body, err := encodeBody(payload)
	if err != nil {
		return fmt.Errorf("encode %s request: %v", method, err)
	}
	traceID := newTraceID()
	if err := c.gate.enter(ctx); err != nil {
		return gateError(err, traceID)
	}
	defer c.gate.leave()

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(c.timeout, func() { cancel(errIdle) })
	defer idle.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/"+method, bytes.NewReader(body))
	if err != nil {
		return &Error{TraceID: traceID, message: "Geofox-Basis-URL ist ungültig", detail: "build request", cause: err}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("geofox-auth-type", "HmacSHA1")
	req.Header.Set("geofox-auth-user", c.user)
	req.Header.Set("geofox-auth-signature", c.sign(body))
	req.Header.Set("X-Platform", "mobile")
	req.Header.Set("X-TraceId", traceID)
	req.Header.Set("User-Agent", userAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return unreachable(ctx, err, traceID)
	}
	defer resp.Body.Close()
	respBody := &responseBody{source: resp.Body, remaining: limit, idle: idle, timeout: c.timeout}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return c.statusError(resp, respBody, traceID)
	}

	err = consume(respBody)
	var geofoxErr *Error
	if err != nil && respBody.err == nil && !errors.As(err, &geofoxErr) {
		// The content is unusable. Whether the response is also too large
		// decides what to report, so look at the rest of it.
		io.Copy(io.Discard, respBody)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(respBody.err, errResponseTooLarge):
		return &Error{TraceID: traceID, message: "Geofox liefert eine zu große Antwort", detail: "response is too large"}
	case errors.Is(respBody.err, errInvalidUTF8):
		return &Error{TraceID: traceID, message: "Geofox liefert eine ungültige Antwort", detail: "response is not valid UTF-8"}
	case respBody.err != nil:
		return unreachable(ctx, respBody.err, traceID)
	case errors.As(err, &geofoxErr):
		geofoxErr.TraceID = traceID
		return geofoxErr
	case errors.Is(err, errNotObject):
		return &Error{TraceID: traceID, message: "Geofox liefert kein Antwortobjekt", detail: "response is not a JSON object"}
	}
	return &Error{TraceID: traceID, message: "Geofox liefert eine ungültige Antwort", detail: "response is not valid JSON", cause: err}
}

// call sends a request whose response fits in memory and returns the
// response object after checking its return code.
func (c *Client) call(ctx context.Context, method string, payload any) (map[string]json.RawMessage, error) {
	var root map[string]json.RawMessage
	err := c.exchange(ctx, method, payload, maxResponseBytes, func(body io.Reader) error {
		raw, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		root, err = decodeObject(raw)
		if err != nil {
			return err
		}
		return checkReturnCode(root["returnCode"], root["errorText"])
	})
	if err != nil {
		return nil, err
	}
	return root, nil
}

// decodeObject parses raw, which must hold one JSON object.
func decodeObject(raw []byte) (map[string]json.RawMessage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return nil, errNotObject
		}
		return nil, err
	}
	if root == nil {
		return nil, errNotObject
	}
	return root, nil
}

// checkReturnCode returns an *Error unless the GTI returnCode is "OK".
func checkReturnCode(returnCode, errorText json.RawMessage) error {
	code := textOf(returnCode)
	if code == "OK" {
		return nil
	}
	if !isTruthy(returnCode) {
		code = ""
	}
	text := ""
	if isTruthy(errorText) {
		text = textOf(errorText)
	}
	return returnCodeError(code, text)
}

// statusError translates a response whose status is not a success.
func (c *Client) statusError(resp *http.Response, body *responseBody, traceID string) *Error {
	retry := retryAfter(resp.Header.Get("Retry-After"), time.Now())
	status := resp.StatusCode
	switch status {
	case http.StatusTooManyRequests:
		e := &Error{
			Kind:       KindRateLimit,
			HTTPStatus: status,
			RetryAfter: retry,
			TraceID:    traceID,
			message:    "Geofox-Anfragelimit erreicht – bitte später erneut versuchen.",
			detail:     "Geofox limits requests",
		}
		if retry > 0 {
			if err := c.gate.postpone(retry); err != nil {
				e.cause = fmt.Errorf("remember the pause: %w", err)
			}
		}
		return e
	case http.StatusBadRequest:
		if e := rejection(body); e != nil {
			e.HTTPStatus = status
			e.RetryAfter = retry
			e.TraceID = traceID
			return e
		}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{
			Kind:       KindCredentials,
			HTTPStatus: status,
			TraceID:    traceID,
			message:    "Geofox-Zugangsdaten oder Berechtigungen wurden abgelehnt.",
			detail:     "Geofox refused the credentials",
		}
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		return &Error{
			Kind:       KindTemporary,
			HTTPStatus: status,
			TraceID:    traceID,
			message:    messageUnreachable,
			detail:     "Geofox is unavailable",
		}
	}
	return &Error{
		HTTPStatus: status,
		TraceID:    traceID,
		message:    "Geofox antwortet mit HTTP " + strconv.Itoa(status),
		detail:     "unexpected HTTP status",
	}
}

// rejection reads the body of an HTTP 400 response and returns the error
// its GTI return code stands for, or nil if the body does not carry one.
func rejection(body io.Reader) *Error {
	raw, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		return nil
	}
	root, err := decodeObject(raw)
	if err != nil {
		return nil
	}
	returnCode := bytes.TrimSpace(root["returnCode"])
	if len(returnCode) == 0 || returnCode[0] != '"' {
		return nil
	}
	text := ""
	if isTruthy(root["errorText"]) {
		text = textOf(root["errorText"])
	}
	return returnCodeError(textOf(returnCode), text)
}

// gateError translates a refusal of the gate.
func gateError(err error, traceID string) *Error {
	var postponed *postponedError
	if errors.As(err, &postponed) {
		return &Error{
			Kind:       KindRateLimit,
			HTTPStatus: http.StatusTooManyRequests,
			RetryAfter: postponed.retryAfter,
			TraceID:    traceID,
			message:    "Geofox-Anfragelimit aktiv – erneuter Versuch nach Wartezeit.",
			detail:     "a remembered pause is in effect",
		}
	}
	return &Error{
		Kind:    KindTemporary,
		TraceID: traceID,
		message: messageGateBlocked,
		detail:  "request gate is unavailable",
		cause:   err,
	}
}

// unreachable translates a transport failure.
func unreachable(ctx context.Context, err error, traceID string) *Error {
	if errors.Is(context.Cause(ctx), errIdle) {
		err = errIdle
	}
	return &Error{
		Kind:    KindTemporary,
		TraceID: traceID,
		message: messageUnreachable,
		detail:  "Geofox is unreachable",
		cause:   err,
	}
}

// encodeBody serializes a request the way GTI signatures have always been
// computed here: compact JSON with non-ASCII and HTML characters verbatim.
func encodeBody(payload any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// sign returns the GTI signature of body: its HMAC-SHA1 under the password,
// in base64.
func (c *Client) sign(body []byte) string {
	mac := hmac.New(sha1.New, c.key)
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// newTraceID returns a random version 4 UUID.
func newTraceID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

// A responseBody reads a response under the rules all responses share: it
// stops at a size limit, rejects text that is not UTF-8 and pushes the idle
// timeout back whenever data arrives.
type responseBody struct {
	source    io.Reader
	remaining int64 // bytes the response may still deliver
	idle      *time.Timer
	timeout   time.Duration
	// pending holds the first bytes of a character that a read cut off.
	pending  [utf8.UTFMax]byte
	npending int
	// err is the first failure of the body itself, as opposed to failures
	// of whoever interprets it.
	err error
}

func (b *responseBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	n, err := b.source.Read(p)
	if n > 0 {
		b.idle.Reset(b.timeout)
		b.remaining -= int64(n)
		if b.remaining < 0 {
			b.err = errResponseTooLarge
			return 0, b.err
		}
		if !b.acceptUTF8(p[:n]) {
			b.err = errInvalidUTF8
			return 0, b.err
		}
	}
	switch {
	case err == io.EOF && b.npending > 0:
		b.err = errInvalidUTF8
		return 0, b.err
	case err != nil && err != io.EOF:
		b.err = err
	}
	return n, err
}

// acceptUTF8 reports whether chunk continues valid UTF-8 text. A character
// cut off at the end of chunk is kept for the next call.
func (b *responseBody) acceptUTF8(chunk []byte) bool {
	data := chunk
	if b.npending > 0 {
		data = append(b.pending[:b.npending:b.npending], chunk...)
	}
	complete, rest := data, []byte(nil)
	for i := len(data) - 1; i >= 0 && i > len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				complete, rest = data[:i], data[i:]
			}
			break
		}
	}
	b.npending = copy(b.pending[:], rest)
	return utf8.Valid(complete)
}
