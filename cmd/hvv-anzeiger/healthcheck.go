package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/google/subcommands"
)

// defaultPort is the port of the web service when neither the flag nor
// HVV_WEB_PORT says otherwise.
const defaultPort = "8080"

// healthcheckCommand implements "healthcheck": it asks the web service on this
// machine whether it is alive, for use as a container health check.
type healthcheckCommand struct {
	env env

	port     string
	certFile string
	timeout  time.Duration
}

func (*healthcheckCommand) Name() string { return "healthcheck" }

func (*healthcheckCommand) Synopsis() string {
	return "prüfen, ob der Webdienst auf diesem Rechner antwortet"
}

func (*healthcheckCommand) Usage() string {
	return `healthcheck [--port <Port>] [--tls_certfile <Datei>] [--timeout <Dauer>]
  Fragt /_healthz auf 127.0.0.1 ab und endet nur dann mit Status 0, wenn der
  Dienst mit 204 antwortet. Mit Zertifikatsdatei wird HTTPS gesprochen und
  genau das Zertifikat aus dieser Datei akzeptiert.
`
}

func (c *healthcheckCommand) SetFlags(f *flag.FlagSet) {
	port := c.env.getenv("HVV_WEB_PORT")
	if port == "" {
		port = defaultPort
	}
	f.StringVar(&c.port, "port", port, "Port des Webdienstes (Vorgabe aus HVV_WEB_PORT)")
	f.StringVar(&c.certFile, "tls_certfile", c.env.getenv("HVV_WEB_TLS_CERTFILE"), "TLS-Zertifikat des Webdienstes (Vorgabe aus HVV_WEB_TLS_CERTFILE); ohne Angabe HTTP")
	f.DurationVar(&c.timeout, "timeout", 2*time.Second, "längste Wartezeit auf die Antwort")
}

func (c *healthcheckCommand) Execute(ctx context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	if err := c.probe(ctx); err != nil {
		fmt.Fprintf(c.env.stderr, "Healthcheck fehlgeschlagen: %v\n", err)
		return subcommands.ExitFailure
	}
	return subcommands.ExitSuccess
}

// probe returns nil if the web service on this machine answers /_healthz
// with 204 No Content within the timeout.
func (c *healthcheckCommand) probe(ctx context.Context) error {
	port, err := strconv.Atoi(c.port)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%q ist kein gültiger Port", c.port)
	}
	if c.timeout <= 0 {
		return fmt.Errorf("--timeout %v muss größer als null sein", c.timeout)
	}

	// A new Transport, unlike the default one, takes no proxy from the
	// environment. The request must reach this machine directly.
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	scheme := "http"
	if c.certFile != "" {
		pinned, err := leafCertificate(c.certFile)
		if err != nil {
			return err
		}
		transport.TLSClientConfig = pinnedTo(pinned)
		scheme = "https"
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   c.timeout,
		// A redirect is not the answer of a healthy service.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	target := scheme + "://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + "/_healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("/_healthz antwortet mit Status %d statt 204", resp.StatusCode)
	}
	return nil
}

// leafCertificate returns the first certificate of the PEM file at path in
// DER form. The web service presents that certificate; any further ones in
// the file form its chain.
func leafCertificate(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, fmt.Errorf("%s enthält kein Zertifikat", path)
		}
		if block.Type == "CERTIFICATE" {
			return block.Bytes, nil
		}
	}
}

// pinnedTo returns a TLS configuration that accepts a server if and only if
// it presents exactly the certificate leaf, given in DER form.
//
// The usual verification cannot be used here. The certificate names the host
// that clients of the service connect to, never 127.0.0.1, and it may be
// issued by a private authority that this machine does not trust. Comparing
// the presented certificate with the one the service was configured with is
// stricter than both checks: no other certificate is accepted, whoever
// signed it.
func pinnedTo(leaf []byte) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Replaced by the comparison in VerifyConnection, see above.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || !bytes.Equal(state.PeerCertificates[0].Raw, leaf) {
				return errors.New("der Dienst zeigt ein anderes Zertifikat als das konfigurierte")
			}
			return nil
		},
	}
}
