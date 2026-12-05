package board

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

const (
	// cacheSchema is the version of the cache file this release reads and
	// writes. A file of another version counts as no cache.
	cacheSchema = 2

	maxCacheBytes = 128 * 1024
	maxCacheText  = 160
	maxCacheDelay = 86_400
	keySize       = 32
	// maxFutureSkew is how far in the future a cache may claim to have been
	// written before it is taken for a product of a wrong clock.
	maxFutureSkew = 5 * time.Second
)

// errNoCache reports that there is no cache this release can read: the file
// is missing or follows another schema. It is the expected outcome of a
// first start and of an update, not a fault.
var errNoCache = errors.New("no departure cache in the current format")

// errNotPrivate reports a file or directory that other users could have
// written or exchanged.
var errNotPrivate = errors.New("not private to this user")

// A cache keeps the last departures in a file so that a restart during an
// outage of Geofox still has something to show.
//
// The file is the JSON object
//
//	{"schema_version":2,"payload":"<base64>","mac":"<hex>"}
//
// where payload holds the bytes of a JSON document with the fields source,
// fetched_at and departures, and mac is the HMAC-SHA256 of exactly those
// bytes under the key in departures.key next to the file. The key never
// leaves the directory, so content that was changed, or written for another
// installation, is recognized and ignored.
//
// Both files must be regular files of the current user that nobody else can
// write or read. A cache is not safe for concurrent use.
type cache struct {
	path    string
	keyPath string
}

func newCache(path string) *cache {
	return &cache{path: path, keyPath: filepath.Join(filepath.Dir(path), "departures.key")}
}

// A snapshot is one answer of Geofox and the time it was received.
type snapshot struct {
	departures []geofox.Departure
	fetchedAt  time.Time
}

type cacheFile struct {
	SchemaVersion int    `json:"schema_version"`
	Payload       []byte `json:"payload"`
	MAC           string `json:"mac"`
}

type cachePayload struct {
	Source     string            `json:"source"`
	FetchedAt  string            `json:"fetched_at"`
	Departures []cachedDeparture `json:"departures"`
}

type cachedDeparture struct {
	Line          string `json:"line"`
	Destination   string `json:"destination"`
	DepartureTime string `json:"departure_time"`
	DelaySeconds  int    `json:"delay_seconds"`
	Cancelled     bool   `json:"cancelled"`
	StationLabel  string `json:"station_label"`
	Product       string `json:"product"`
}

// fingerprint identifies the settings that decide which departures Geofox
// returns. Credentials and display settings are not part of it.
func fingerprint(cfg *config.Config) string {
	h := sha256.New()
	// Every value is preceded by its length, so that no two different
	// configurations produce the same input.
	number := func(n int) {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		h.Write(b[:])
	}
	text := func(values ...string) {
		for _, v := range values {
			number(len(v))
			h.Write([]byte(v))
		}
	}
	text(cfg.API.BaseURL)
	number(cfg.API.Version)
	number(cfg.API.MaxTimeOffsetMinutes)
	number(len(cfg.Stations))
	for _, s := range cfg.Stations {
		text(s.Name, s.City, s.ID, s.Label)
		number(len(s.Routes))
		for _, r := range s.Routes {
			text(r.Line, r.Destination, r.LineID, r.Product, r.FilterMode)
			number(len(r.FilterStationIDs))
			text(r.FilterStationIDs...)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// load returns the snapshot that was saved for source.
//
// It returns errNoCache if nothing was saved in the current format, and
// another error if the files are unsafe, damaged, forged, written for a
// different source or dated in the future of now.
func (c *cache) load(source string, now time.Time) (snapshot, error) {
	raw, err := readPrivateFile(c.path, maxCacheBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return snapshot{}, errNoCache
	}
	if err != nil {
		return snapshot{}, fmt.Errorf("read cache: %w", err)
	}
	var file cacheFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return snapshot{}, fmt.Errorf("parse cache: %w", err)
	}
	if file.SchemaVersion != cacheSchema {
		return snapshot{}, errNoCache
	}
	key, err := c.loadKey()
	if err != nil {
		return snapshot{}, fmt.Errorf("read cache key: %w", err)
	}
	mac, err := hex.DecodeString(file.MAC)
	if err != nil || !hmac.Equal(mac, sign(key, file.Payload)) {
		return snapshot{}, errors.New("cache signature does not match")
	}
	var payload cachePayload
	if err := json.Unmarshal(file.Payload, &payload); err != nil {
		return snapshot{}, fmt.Errorf("parse cache payload: %w", err)
	}
	if payload.Source != source {
		return snapshot{}, errors.New("cache belongs to another configuration")
	}
	result, err := payload.snapshot()
	if err != nil {
		return snapshot{}, err
	}
	if result.fetchedAt.Sub(now) > maxFutureSkew {
		return snapshot{}, errors.New("cache is dated in the future")
	}
	return result, nil
}

// save replaces the cache with s, creating the key first if there is none.
func (c *cache) save(s snapshot, source string) error {
	payload := cachePayload{
		Source:     source,
		FetchedAt:  s.fetchedAt.Format(time.RFC3339Nano),
		Departures: []cachedDeparture{},
	}
	for _, d := range s.departures {
		payload.Departures = append(payload.Departures, cachedDeparture{
			Line:          d.Line,
			Destination:   d.Destination,
			DepartureTime: d.Time.Format(time.RFC3339Nano),
			DelaySeconds:  d.DelaySeconds,
			Cancelled:     d.Cancelled,
			StationLabel:  d.StationLabel,
			Product:       d.Product,
		})
	}
	// What cannot be loaded again is not worth saving.
	if _, err := payload.snapshot(); err != nil {
		return err
	}
	encoded := encodeJSON(payload)
	if err := checkPrivateDir(filepath.Dir(c.path)); err != nil {
		return err
	}
	key, err := c.ensureKey()
	if err != nil {
		return fmt.Errorf("prepare cache key: %w", err)
	}
	// The limits on the number of departures and on their texts keep the
	// file well below maxCacheBytes.
	return atomicfile.Write(c.path, encodeJSON(cacheFile{
		SchemaVersion: cacheSchema,
		Payload:       encoded,
		MAC:           hex.EncodeToString(sign(key, encoded)),
	}))
}

// encodeJSON encodes a value that consists of text, numbers and booleans
// only, which cannot fail. Characters such as "<" are written as they are.
func encodeJSON(v any) []byte {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	encoder.Encode(v) // cannot fail, see above
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func sign(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return mac.Sum(nil)
}

func (c *cache) loadKey() ([]byte, error) {
	key, err := readPrivateFile(c.keyPath, keySize)
	if err != nil {
		return nil, err
	}
	if len(key) != keySize {
		return nil, errors.New("cache key has the wrong size")
	}
	return key, nil
}

// ensureKey returns the key, creating it if it does not exist. A key that
// exists but is unusable, as after an interrupted first write, is replaced;
// the cache signed with it could not have been verified anyway.
func (c *cache) ensureKey() ([]byte, error) {
	key := make([]byte, keySize)
	rand.Read(key) // never fails, see crypto/rand
	err := createPrivateFile(c.keyPath, key)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if existing, err := c.loadKey(); err == nil {
		return existing, nil
	}
	if err := atomicfile.Write(c.keyPath, key); err != nil {
		return nil, err
	}
	return key, nil
}

// snapshot validates p and converts it.
func (p cachePayload) snapshot() (snapshot, error) {
	if len(p.Departures) > maxFetched {
		return snapshot{}, fmt.Errorf("cache holds %d departures, at most %d are allowed", len(p.Departures), maxFetched)
	}
	fetchedAt, err := time.Parse(time.RFC3339Nano, p.FetchedAt)
	if err != nil {
		return snapshot{}, fmt.Errorf("cache fetch time: %w", err)
	}
	result := snapshot{fetchedAt: fetchedAt}
	for i, d := range p.Departures {
		departure, err := d.departure()
		if err != nil {
			return snapshot{}, fmt.Errorf("cached departure %d: %w", i+1, err)
		}
		result.departures = append(result.departures, departure)
	}
	return result, nil
}

func (d cachedDeparture) departure() (geofox.Departure, error) {
	for _, text := range []struct {
		name, value string
		required    bool
	}{
		{name: "line", value: d.Line, required: true},
		{name: "destination", value: d.Destination, required: true},
		{name: "station label", value: d.StationLabel},
		{name: "product", value: d.Product},
	} {
		if err := checkCacheText(text.value, text.required); err != nil {
			return geofox.Departure{}, fmt.Errorf("%s: %w", text.name, err)
		}
	}
	at, err := time.Parse(time.RFC3339Nano, d.DepartureTime)
	if err != nil {
		return geofox.Departure{}, fmt.Errorf("departure time: %w", err)
	}
	if d.DelaySeconds < -maxCacheDelay || d.DelaySeconds > maxCacheDelay {
		return geofox.Departure{}, fmt.Errorf("delay of %d seconds is out of range", d.DelaySeconds)
	}
	return geofox.Departure{
		Line:         d.Line,
		Destination:  d.Destination,
		Time:         at,
		DelaySeconds: d.DelaySeconds,
		Cancelled:    d.Cancelled,
		StationLabel: d.StationLabel,
		Product:      d.Product,
	}, nil
}

// checkCacheText accepts text of bounded length without control or other
// unprintable characters. Required text must not be blank.
func checkCacheText(value string, required bool) error {
	switch {
	case utf8.RuneCountInString(value) > maxCacheText:
		return errors.New("text is too long")
	case required && strings.TrimSpace(value) == "":
		return errors.New("text is empty")
	case strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsPrint(r) }):
		return errors.New("text contains unprintable characters")
	}
	return nil
}
