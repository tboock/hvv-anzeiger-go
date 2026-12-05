// Command hvv-anzeiger runs and administers the backend of the HVV departure
// board.
//
// Usage:
//
//	hvv-anzeiger <command> [flags]
//
// The commands run the web service (serve), prepare a new installation
// (init), check a running service (healthcheck), back up, restore and edit
// the configuration file
// (config-export, config-backups, config-backup, config-preview,
// config-apply, config-stations) and convert a configuration of an earlier
// format to the current one (config-convert). Run "hvv-anzeiger help" for the
// list and "hvv-anzeiger help <command>" for the flags of one command.
//
// Exit status 0 means success. The configuration commands return 2 when
// input was rejected or a file could not be accessed and 3 when the
// configuration was changed by someone else in the meantime.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	_ "time/tzdata" // Container images of the service carry no time zone database.

	"github.com/google/subcommands"
)

// version is the release this program belongs to.
const version = "0.1.0"

// program is the name of the command in messages.
const program = "hvv-anzeiger"

// Exit statuses in addition to those of the subcommands package.
const (
	// exitRejected reports rejected input or a failed file access.
	exitRejected subcommands.ExitStatus = 2
	// exitConflict reports that the configuration changed in the meantime.
	exitConflict subcommands.ExitStatus = 3
)

// The groups under which "hvv-anzeiger help" lists the commands.
const (
	groupService = "den Dienst"
	groupConfig  = "die Konfiguration"
)

// An env is the part of the process environment that commands use. main fills
// it from the operating system; tests substitute their own.
type env struct {
	// stdout receives the result of a command.
	stdout io.Writer
	// stderr receives messages for the person running the command.
	stderr io.Writer
	// getenv returns the value of an environment variable, or "".
	getenv func(string) string
	// log receives diagnostics. run sets it.
	log *slog.Logger
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:], env{
		stdout: os.Stdout,
		stderr: os.Stderr,
		getenv: os.Getenv,
	}))
}

// run executes the command line args and returns the exit status of the
// process. It stops waiting for the command when ctx is cancelled or the
// process is asked to terminate.
func run(ctx context.Context, args []string, e env) int {
	logger, err := newLogger(e.stderr, e.getenv("LOG_LEVEL"))
	if err != nil {
		fmt.Fprintln(e.stderr, err)
		return int(subcommands.ExitUsageError)
	}
	e.log = logger

	flags := flag.NewFlagSet(program, flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	commander := subcommands.NewCommander(flags, program)
	commander.Output = e.stdout
	commander.Error = e.stderr
	commander.Explain = func(w io.Writer) { explain(w, commander) }
	commander.ExplainGroup = func(w io.Writer, group *subcommands.CommandGroup) {
		explainGroup(w, commander, group)
	}
	register(commander, e)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return int(subcommands.ExitSuccess)
		}
		return int(subcommands.ExitUsageError)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return int(commander.Execute(ctx))
}

// register adds every command to commander. A new command takes one line.
func register(commander *subcommands.Commander, e env) {
	commander.Register(commander.HelpCommand(), "")
	commander.Register(commander.FlagsCommand(), "")
	commander.Register(commander.CommandsCommand(), "")

	commander.Register(&serveCommand{env: e}, groupService)
	commander.Register(&initCommand{env: e}, groupService)
	commander.Register(&healthcheckCommand{env: e}, groupService)
	commander.Register(&versionCommand{env: e}, groupService)

	commander.Register(&exportCommand{env: e}, groupConfig)
	commander.Register(&backupsCommand{env: e}, groupConfig)
	commander.Register(&backupCommand{env: e}, groupConfig)
	commander.Register(&previewCommand{env: e}, groupConfig)
	commander.Register(&applyCommand{env: e}, groupConfig)
	commander.Register(&stationsCommand{env: e}, groupConfig)
	commander.Register(&convertCommand{env: e}, groupConfig)
}

// explain prints the overview of all commands.
func explain(w io.Writer, commander *subcommands.Commander) {
	fmt.Fprintf(w, "Aufruf: %s <Befehl> [Optionen]\n\n", program)
	commander.VisitGroups(func(group *subcommands.CommandGroup) {
		commander.ExplainGroup(w, group)
	})
	fmt.Fprintf(w, "Die Optionen eines Befehls zeigt \"%s help <Befehl>\".\n", program)
}

// explainGroup prints the commands of one group with what they do.
func explainGroup(w io.Writer, commander *subcommands.Commander, group *subcommands.CommandGroup) {
	heading := "Allgemeine Befehle:"
	if name := group.Name(); name != "" {
		heading = "Befehle für " + name + ":"
	}
	fmt.Fprintln(w, heading)
	commander.VisitCommands(func(g *subcommands.CommandGroup, command subcommands.Command) {
		if g == group {
			fmt.Fprintf(w, "\t%-16s %s\n", command.Name(), command.Synopsis())
		}
	})
	fmt.Fprintln(w)
}

// newLogger returns a logger that writes records of at least the named level
// to w. The names are those of the LOG_LEVEL variable: DEBUG, INFO, WARNING
// and ERROR, in any case. An empty name means INFO.
func newLogger(w io.Writer, name string) (*slog.Logger, error) {
	var level slog.Level
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "DEBUG":
		level = slog.LevelDebug
	case "", "INFO":
		level = slog.LevelInfo
	case "WARNING", "WARN":
		level = slog.LevelWarn
	case "ERROR":
		level = slog.LevelError
	default:
		return nil, fmt.Errorf("LOG_LEVEL %q ist unbekannt; erlaubt sind DEBUG, INFO, WARNING und ERROR", name)
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})), nil
}

// usageError prints why the command line of a command is not acceptable and
// returns the exit status for it.
func (e env) usageError(format string, args ...any) subcommands.ExitStatus {
	fmt.Fprintf(e.stderr, format+"\n", args...)
	return subcommands.ExitUsageError
}

// rejectArguments returns a usage error if f holds arguments after the flags.
// No command takes any; an argument is most likely a flag without its dashes.
func (e env) rejectArguments(f *flag.FlagSet) (subcommands.ExitStatus, bool) {
	if f.NArg() == 0 {
		return subcommands.ExitSuccess, false
	}
	return e.usageError("Unerwartetes Argument %q; Optionen beginnen mit --", f.Arg(0)), true
}

// versionCommand implements "version".
type versionCommand struct {
	env env
}

func (*versionCommand) Name() string     { return "version" }
func (*versionCommand) Synopsis() string { return "Version des Programms ausgeben" }
func (*versionCommand) Usage() string {
	return "version\n  Gibt die Version des Programms aus.\n"
}
func (*versionCommand) SetFlags(*flag.FlagSet) {}

func (c *versionCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	fmt.Fprintln(c.env.stdout, program, version)
	return subcommands.ExitSuccess
}
