package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// defaultWebEnv is where the access settings live when neither the flag nor
// HVV_WEB_ENV_FILE says otherwise.
const defaultWebEnv = "var/web.env"

// initCommand implements "init": it prepares the private web.env file of a
// new installation and completes one that lacks an entry.
type initCommand struct {
	env env

	webEnv          string
	showDeviceToken bool
}

func (*initCommand) Name() string { return "init" }

func (*initCommand) Synopsis() string {
	return "Zugangsdatei web.env für eine neue Installation anlegen"
}

func (*initCommand) Usage() string {
	return `init [--web_env <Datei>] [--show_device_token]
  Legt die private Zugangsdatei an: den Hash des Erstpassworts mit der Pflicht,
  es bei der ersten Anmeldung zu ändern, und einen zufälligen CYD-Schlüssel für
  ESP32-Anzeigen. Eine vorhandene Datei wird nur ergänzt; ein eigenes
  Webpasswort und ein vorhandener Schlüssel bleiben erhalten. Der Befehl kann
  beliebig oft wiederholt werden.
`
}

func (c *initCommand) SetFlags(f *flag.FlagSet) {
	path := c.env.getenv("HVV_WEB_ENV_FILE")
	if path == "" {
		path = defaultWebEnv
	}
	f.StringVar(&c.webEnv, "web_env", path, "Pfad der Zugangsdatei (Vorgabe aus HVV_WEB_ENV_FILE)")
	f.BoolVar(&c.showDeviceToken, "show_device_token", false, "den CYD-Schlüssel ausgeben, um ihn in einer ESP32-Anzeige einzutragen")
}

func (c *initCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}

	existed := true
	if _, err := os.Lstat(c.webEnv); errors.Is(err, fs.ErrNotExist) {
		existed = false
	}
	settings, err := webauth.LoadSettings(c.webEnv)
	if err != nil {
		fmt.Fprintf(c.env.stderr, "Zugangsdatei %s kann nicht gelesen werden: %v\n", c.webEnv, err)
		return exitRejected
	}

	result, err := complete(settings)
	if err != nil {
		fmt.Fprintf(c.env.stderr, "Erstpasswort kann nicht vorbereitet werden: %v\n", err)
		return exitRejected
	}
	state := "unverändert"
	if result.settings != settings {
		if err := result.settings.Save(c.webEnv); err != nil {
			fmt.Fprintf(c.env.stderr, "Zugangsdatei %s kann nicht geschrieben werden: %v\n", c.webEnv, err)
			return exitRejected
		}
		state = "ergänzt"
		if !existed {
			state = "angelegt"
		}
	}

	out := c.env.stdout
	fmt.Fprintf(out, "Zugangsdatei %s: %s\n", state, c.webEnv)
	fmt.Fprintf(out, "Benutzername: %s\n", webauth.Username)
	switch {
	case result.initialPassword:
		fmt.Fprintf(out, "Erstpasswort: %s (muss bei der ersten Anmeldung geändert werden)\n", webauth.InitialPassword)
	case result.settings.MustChange:
		fmt.Fprintln(out, "Webpasswort: bereits gesetzt, muss bei der nächsten Anmeldung geändert werden")
	default:
		fmt.Fprintln(out, "Webpasswort: bereits individuell gesetzt, bleibt unverändert")
	}
	switch {
	case c.showDeviceToken:
		fmt.Fprintf(out, "CYD-Schlüssel: %s\n", result.settings.DeviceToken)
	case result.newToken:
		fmt.Fprintln(out, "CYD-Schlüssel: neu erzeugt (Anzeige mit --show_device_token)")
	default:
		fmt.Fprintln(out, "CYD-Schlüssel: vorhanden (Anzeige mit --show_device_token)")
	}
	return subcommands.ExitSuccess
}

// A completion is the outcome of completing access settings.
type completion struct {
	settings webauth.Settings
	// initialPassword reports that the web password is the publicly
	// documented one.
	initialPassword bool
	// newToken reports that the device token was created just now.
	newToken bool
}

// complete returns s with everything a usable installation needs: a web
// password, which is the publicly documented initial password unless one is
// set, the obligation to change it for as long as it is the initial one, and
// a device token.
//
// An individual password and an existing token are never replaced, and the
// obligation to change the password is never lifted.
func complete(s webauth.Settings) (completion, error) {
	result := completion{settings: s}
	if s.PasswordHash == "" {
		hash, err := webauth.HashPassword(webauth.InitialPassword)
		if err != nil {
			return completion{}, err
		}
		result.settings.PasswordHash = hash
		result.initialPassword = true
	} else {
		result.initialPassword = webauth.VerifyPassword(webauth.InitialPassword, s.PasswordHash)
	}
	if result.initialPassword {
		result.settings.MustChange = true
	}
	if s.DeviceToken == "" {
		result.settings.DeviceToken = webauth.NewToken()
		result.newToken = true
	}
	return result, nil
}
