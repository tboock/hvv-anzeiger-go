// Command fixtureserver runs the web service with a deterministic departure
// board for the browser tests.
//
// Usage:
//
//	fixtureserver --port <port>
//
// It is the real web server with the real departure board. Only Geofox is
// replaced: a scripted stand-in answers every request for departures with the
// same three departures relative to the current time, one delayed, one
// cancelled and one with over-long names. All state lives in a temporary
// directory that is removed when the program ends.
//
// The service listens on the loopback interface without a password. It is a
// test fixture and must not be used to serve real data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // The fixture must not depend on the host's zone database.

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
	"github.com/tboock/hvv-anzeiger-go/internal/web"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// version is what the fixture reports where a release is expected.
const version = "fixture"

// kioskConfig is the configuration of the fixture. The station labels have
// the largest length a configuration allows, and the last route carries names
// without a place to break, to stress the layout of the display page.
const kioskConfig = `{
  "api": {
    "base_url": "https://gti.geofox.de/gti/public",
    "version": 63,
    "refresh_seconds": 15,
    "request_timeout_seconds": 8,
    "max_departures": 5,
    "max_time_offset_minutes": 90,
    "max_stale_age_minutes": 5
  },
  "display": {
    "show_station_label": true,
    "time_mode": "countdown",
    "minute_unit": "min"
  },
  "night_shutdown": {
    "enabled": false,
    "start": "21:00",
    "end": "06:30"
  },
  "stations": [
    {
      "name": "Weistritzstraße",
      "city": "Hamburg",
      "id": "Master:82039",
      "label": "WEI",
      "routes": [
        {
          "line": "U2",
          "destination": "Niendorf Nord"
        }
      ]
    },
    {
      "name": "Recknitzstraße",
      "city": "Hamburg",
      "id": "Master:82015",
      "label": "REC",
      "routes": [
        {
          "line": "S1",
          "destination": "Hamburg Airport"
        },
        {
          "line": "BuslinieMitSehrLangemNamen12345",
          "destination": "ZielMitSehrLangemUnunterbrochenemText123456789"
        }
      ]
    }
  ]
}
`

// kioskDepartures is the answer of the stand-in to every departureList
// request. Offsets count from the time of the request, so the board always
// shows departures in 4, 7 and 12 minutes.
const kioskDepartures = `{
  "returnCode": "OK",
  "departures": [
    {
      "line": {
        "name": "U2",
        "direction": "Niendorf Nord über eine sehr lange Umsteigehaltestelle",
        "type": {"simpleType": "UBAHN"}
      },
      "station": {"id": "Master:82039"},
      "timeOffset": 1,
      "delay": 180
    },
    {
      "line": {
        "name": "S1",
        "direction": "Hamburg Airport",
        "type": {"simpleType": "SBAHN"}
      },
      "station": {"id": "Master:82015"},
      "timeOffset": 7,
      "delay": 0,
      "cancelled": true
    },
    {
      "line": {
        "name": "BuslinieMitSehrLangemNamen12345",
        "direction": "ZielMitSehrLangemUnunterbrochenemText123456789",
        "type": {"simpleType": "BUS"}
      },
      "station": {"id": "Master:82015"},
      "timeOffset": 12,
      "delay": 0
    }
  ]
}`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "fixtureserver:", err)
		}
		os.Exit(1)
	}
}

// run serves the fixture until the process is asked to stop. It writes the
// address of the service to stdout once the service accepts connections.
func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("fixtureserver", flag.ContinueOnError)
	flags.SetOutput(stderr)
	port := flags.Int("port", 0, "port on 127.0.0.1 to listen on; 0 picks a free one")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *port < 0 || *port > 65535 {
		return fmt.Errorf("--port %d is not a port", *port)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dir, err := os.MkdirTemp("", "hvv-fixture-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	standIn, err := geofoxtest.Start()
	if err != nil {
		return fmt.Errorf("start the Geofox stand-in: %w", err)
	}
	defer standIn.Close()
	standIn.Respond("departureList", geofoxtest.Response{Body: kioskDepartures})

	server, err := newServer(dir, standIn, slog.New(slog.NewTextHandler(stderr, nil)))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "http://%s\n", listener.Addr())
	return server.Serve(ctx, listener)
}

// newServer returns the web server of a service whose files live in dir and
// whose Geofox requests go to standIn.
func newServer(dir string, standIn *geofoxtest.Server, logger *slog.Logger) (*web.Server, error) {
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(kioskConfig), 0o600); err != nil {
		return nil, err
	}
	credentialsPath := filepath.Join(dir, "credentials.env")
	// The stand-in accepts any credentials; the client only needs some.
	if err := geofox.SaveCredentials(credentialsPath, geofox.Credentials{User: "fixture", Password: "fixture"}); err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		return nil, err
	}

	store, err := config.NewStore(configPath, config.StoreOptions{ProducerVersion: version, Logger: logger})
	if err != nil {
		return nil, err
	}
	departures, err := board.New(board.Options{
		ConfigPath:         configPath,
		CredentialsPath:    credentialsPath,
		StationCachePath:   filepath.Join(dir, "stations.json"),
		DepartureCachePath: filepath.Join(dir, "departures.json"),
		Gate:               geofox.NewGate(filepath.Join(dir, "geofox-rate-limit.json"), geofox.DefaultMinInterval),
		HTTPClient:         standIn.Client(),
		Location:           zone,
		Logger:             logger,
		Version:            version,
	})
	if err != nil {
		return nil, err
	}
	return web.NewServer(web.Options{
		Store: store,
		// Without a password hash the web interface is open, which is only
		// acceptable because the fixture listens on the loopback interface.
		Auth:            webauth.NewAuthenticator(webauth.Settings{}, filepath.Join(dir, "web.env")),
		Board:           departures,
		CredentialsPath: credentialsPath,
		Location:        zone,
		Logger:          logger,
	})
}
