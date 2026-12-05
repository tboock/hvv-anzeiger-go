//go:build firmware

package firmwaretest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the firmware asks Geofox for. Unlike the backend it has no settings
// for these: it always requests 30 departures within 90 minutes in version
// 63 of the interface, for one to four stations and without a line filter.
const (
	firmwareVersion       = 63
	firmwareMaxList       = 30
	firmwareMaxTimeOffset = 90
	firmwareMaxStations   = 4
)

// A requestCase is one row of the request table of the backend's Geofox
// client, internal/geofox/testdata/requests.json. The table is shared on
// purpose: the firmware carries a second implementation of these requests,
// and the same rows keep the two from drifting apart.
type requestCase struct {
	Name     string            `json:"name"`
	Endpoint string            `json:"endpoint"`
	Body     string            `json:"body"`
	Password string            `json:"password"`
	Headers  map[string]string `json:"headers"`

	// The members below describe a departureList request.
	Version       int               `json:"version"`
	MaxList       int               `json:"max_list"`
	MaxTimeOffset int               `json:"max_time_offset"`
	Now           string            `json:"now"`
	Stations      []json.RawMessage `json:"stations"`
}

// expressible reports whether the firmware can send the request of c.
func (c requestCase) expressible() bool {
	return c.Endpoint == "departureList" &&
		c.Version == firmwareVersion &&
		c.MaxList == firmwareMaxList &&
		c.MaxTimeOffset == firmwareMaxTimeOffset &&
		len(c.Stations) >= 1 && len(c.Stations) <= firmwareMaxStations &&
		!strings.Contains(c.Body, `"filter"`)
}

// firmwareCases is the document that tests/firmware/test_geofox.cpp reads.
type firmwareCases struct {
	Signatures []signatureCase `json:"signatures"`
	Bodies     []bodyCase      `json:"bodies"`
}

// A signatureCase asks the firmware to sign Body with Password.
type signatureCase struct {
	Name     string `json:"name"`
	Body     string `json:"body"`
	Password string `json:"password"`
	Want     string `json:"want"`
}

// A bodyCase asks the firmware for the departureList request for Stations,
// the JSON text of its station list, at the Unix time Epoch.
type bodyCase struct {
	Name     string `json:"name"`
	Stations string `json:"stations"`
	Epoch    int64  `json:"epoch"`
	Want     string `json:"want"`
}

// newFirmwareCases returns what the firmware is checked against: the
// signature of every row, and the body of the rows it can express.
func newFirmwareCases(table []requestCase) (firmwareCases, error) {
	var cases firmwareCases
	for _, c := range table {
		cases.Signatures = append(cases.Signatures, signatureCase{
			Name:     c.Name,
			Body:     c.Body,
			Password: c.Password,
			Want:     c.Headers["geofox-auth-signature"],
		})
		if !c.expressible() {
			continue
		}
		now, err := time.Parse(time.RFC3339Nano, c.Now)
		if err != nil {
			return firmwareCases{}, err
		}
		stations, err := json.Marshal(c.Stations)
		if err != nil {
			return firmwareCases{}, err
		}
		cases.Bodies = append(cases.Bodies, bodyCase{
			Name:     c.Name,
			Stations: string(stations),
			Epoch:    now.Unix(),
			Want:     c.Body,
		})
	}
	return cases, nil
}

// geofoxCasesFile writes the cases for test_geofox.cpp to a temporary file
// and returns its path.
func geofoxCasesFile(t *testing.T) string {
	t.Helper()
	tablePath := filepath.Join(repoRoot, "internal", "geofox", "testdata", "requests.json")
	var table []requestCase
	if err := json.Unmarshal(readFile(t, tablePath), &table); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v", tablePath, err)
	}
	cases, err := newFirmwareCases(table)
	if err != nil {
		t.Fatalf("newFirmwareCases(%s) = %v", tablePath, err)
	}
	if len(cases.Signatures) == 0 || len(cases.Bodies) == 0 {
		t.Fatalf("%s yields %d signatures and %d request bodies for the firmware; both must have cases",
			tablePath, len(cases.Signatures), len(cases.Bodies))
	}
	t.Logf("%s: %d signatures, %d of the departureList requests are ones the firmware can send",
		tablePath, len(cases.Signatures), len(cases.Bodies))

	// The firmware compares bytes, so the texts are written as they are.
	var document bytes.Buffer
	encoder := json.NewEncoder(&document)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(cases); err != nil {
		t.Fatalf("encode the cases for the firmware: %v", err)
	}
	path := filepath.Join(t.TempDir(), "geofox-cases.json")
	if err := os.WriteFile(path, document.Bytes(), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}
	return path
}
