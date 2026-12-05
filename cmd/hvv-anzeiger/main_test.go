package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// ownCommands are the commands this program adds to the helpers of the
// subcommands package.
var ownCommands = []string{
	"serve",
	"init",
	"healthcheck",
	"version",
	"config-export",
	"config-backups",
	"config-backup",
	"config-preview",
	"config-apply",
	"config-stations",
	"config-convert",
}

func TestVersion(t *testing.T) {
	got := invoke(nil, "version")
	want := result{Stdout: "hvv-anzeiger 0.1.0\n"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("version (-want +got):\n%s", diff)
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	got := invoke(nil, "help")
	if got.Status != 0 || got.Stderr != "" {
		t.Fatalf("help: status %d, stderr %q, want status 0 and no message", got.Status, got.Stderr)
	}
	for _, name := range append([]string{"help", "flags", "commands"}, ownCommands...) {
		if !strings.Contains(got.Stdout, "\t"+name+" ") {
			t.Errorf("help does not list %q:\n%s", name, got.Stdout)
		}
	}
	for _, heading := range []string{
		"Aufruf: hvv-anzeiger <Befehl> [Optionen]",
		"Allgemeine Befehle:",
		"Befehle für den Dienst:",
		"Befehle für die Konfiguration:",
	} {
		if !strings.Contains(got.Stdout, heading+"\n") {
			t.Errorf("help lacks the line %q:\n%s", heading, got.Stdout)
		}
	}
}

func TestHelpForOneCommandShowsItsFlags(t *testing.T) {
	got := invoke(nil, "help", "config-apply")
	if got.Status != 0 {
		t.Fatalf("help config-apply: status %d, want 0", got.Status)
	}
	for _, want := range []string{"config-apply [--config <Datei>]", "-base_revision", "-candidate_revision", "-confirm", "-backup_id", "-file"} {
		if !strings.Contains(got.Stdout, want) {
			t.Errorf("help config-apply lacks %q:\n%s", want, got.Stdout)
		}
	}
}

func TestHelpExplainsEveryCommand(t *testing.T) {
	for _, name := range ownCommands {
		t.Run(name, func(t *testing.T) {
			got := invoke(nil, "help", name)
			if got.Status != 0 || got.Stderr != "" {
				t.Errorf("help %s: status %d, stderr %q, want status 0 and no message", name, got.Status, got.Stderr)
			}
			// The usage begins with the command line and goes on with
			// indented sentences.
			if !strings.HasPrefix(got.Stdout, name) || !strings.Contains(got.Stdout, "\n  ") {
				t.Errorf("help %s = %q, want the command line followed by an explanation", name, got.Stdout)
			}
		})
	}
}

func TestCommandLineErrors(t *testing.T) {
	tests := []struct {
		name       string
		vars       map[string]string
		args       []string
		wantStatus int
		wantStderr string // a part of the message
	}{
		{name: "no command", wantStatus: 2, wantStderr: "Aufruf: hvv-anzeiger <Befehl> [Optionen]"},
		{name: "unknown command", args: []string{"serve-nothing"}, wantStatus: 2, wantStderr: "Aufruf: hvv-anzeiger"},
		{name: "unknown top-level flag", args: []string{"--nope", "version"}, wantStatus: 2, wantStderr: "flag provided but not defined: -nope"},
		{name: "top-level help flag", args: []string{"-h"}, wantStatus: 0, wantStderr: "Aufruf: hvv-anzeiger"},
		{
			name:       "unknown log level",
			vars:       map[string]string{"LOG_LEVEL": "LOUD"},
			args:       []string{"version"},
			wantStatus: 2,
			wantStderr: `LOG_LEVEL "LOUD" ist unbekannt; erlaubt sind DEBUG, INFO, WARNING und ERROR`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := invoke(test.vars, test.args...)
			if got.Status != test.wantStatus {
				t.Errorf("status = %d, want %d", got.Status, test.wantStatus)
			}
			if !strings.Contains(got.Stderr, test.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", got.Stderr, test.wantStderr)
			}
			if got.Stdout != "" {
				t.Errorf("stdout = %q, want nothing", got.Stdout)
			}
		})
	}
}

func TestCommandsRejectArguments(t *testing.T) {
	for _, name := range ownCommands {
		t.Run(name, func(t *testing.T) {
			got := invoke(nil, name, "extra")
			want := result{Status: 2, Stderr: "Unerwartetes Argument \"extra\"; Optionen beginnen mit --\n"}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s extra (-want +got):\n%s", name, diff)
			}
		})
	}
}

func TestNewLogger(t *testing.T) {
	tests := []struct {
		name      string
		wantLevel slog.Level // the lowest level that is written
	}{
		{name: "", wantLevel: slog.LevelInfo},
		{name: "debug", wantLevel: slog.LevelDebug},
		{name: "INFO", wantLevel: slog.LevelInfo},
		{name: " Warning ", wantLevel: slog.LevelWarn},
		{name: "WARN", wantLevel: slog.LevelWarn},
		{name: "ERROR", wantLevel: slog.LevelError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			logger, err := newLogger(io.Discard, test.name)
			if err != nil {
				t.Fatalf("newLogger(%q) = %v, want a logger", test.name, err)
			}
			ctx := context.Background()
			if !logger.Enabled(ctx, test.wantLevel) {
				t.Errorf("newLogger(%q) discards level %v", test.name, test.wantLevel)
			}
			if below := test.wantLevel - 1; logger.Enabled(ctx, below) {
				t.Errorf("newLogger(%q) writes level %v, want %v as the lowest", test.name, below, test.wantLevel)
			}
		})
	}

	if _, err := newLogger(io.Discard, "LOUD"); err == nil {
		t.Errorf("newLogger(%q) = nil, want an error", "LOUD")
	}
}

func TestLoggerWritesToStderr(t *testing.T) {
	var stderr bytes.Buffer
	logger, err := newLogger(&stderr, "DEBUG")
	if err != nil {
		t.Fatalf("newLogger(DEBUG) = %v", err)
	}
	logger.Debug("probe")
	if !strings.Contains(stderr.String(), "msg=probe") {
		t.Errorf("log output = %q, want a record with msg=probe", stderr.String())
	}
}

// A brokenPipe is a standard output that cannot be written to.
type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestOutputFailureIsReported(t *testing.T) {
	workIn(t, map[string]string{
		"config.json":    configFile(15),
		"candidate.json": backupFile(30),
		"stations.json":  oneStation,
	})

	tests := []struct {
		name string
		make func(e env) subcommands.Command
		args []string
	}{
		{name: "config-export", make: func(e env) subcommands.Command { return &exportCommand{env: e} }},
		{name: "config-backups", make: func(e env) subcommands.Command { return &backupsCommand{env: e} }},
		{name: "config-backup", make: func(e env) subcommands.Command { return &backupCommand{env: e} }},
		{name: "config-preview", make: func(e env) subcommands.Command { return &previewCommand{env: e} }, args: []string{"--file", "candidate.json"}},
		{name: "config-stations", make: func(e env) subcommands.Command { return &stationsCommand{env: e} }, args: []string{"--stations_file", "stations.json"}},
		{name: "config-convert", make: func(e env) subcommands.Command { return &convertCommand{env: e} }, args: []string{"--file", "config.json"}},
		{
			name: "config-apply",
			make: func(e env) subcommands.Command { return &applyCommand{env: e} },
			args: []string{
				"--file", "candidate.json",
				"--base_revision", config.Revision([]byte(configFile(15))),
				"--candidate_revision", config.Revision([]byte(configFile(30))),
				"--confirm",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stderr bytes.Buffer
			command := test.make(env{
				stdout: brokenPipe{},
				stderr: &stderr,
				getenv: func(string) string { return "" },
			})
			flags := flag.NewFlagSet(test.name, flag.ContinueOnError)
			command.SetFlags(flags)
			if err := flags.Parse(test.args); err != nil {
				t.Fatalf("flags.Parse(%v) = %v", test.args, err)
			}

			got := command.Execute(context.Background(), flags)

			if got != exitRejected || !strings.Contains(stderr.String(), "broken pipe") {
				t.Errorf("%s with a broken standard output = %d, message %q, want %d and the cause", test.name, got, stderr.String(), exitRejected)
			}
			if strings.Contains(stderr.String(), "bleibt erhalten") {
				t.Errorf("%s blames the configuration for a failed output: %q", test.name, stderr.String())
			}
		})
	}
}
