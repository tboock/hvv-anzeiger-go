package repocheck

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// A scriptRun is the outcome of one run of scripts/configure-credentials.sh.
type scriptRun struct {
	Status int
	Output string // standard output and standard error
}

// newCheckout returns a directory that holds the script and the template the
// way a checkout does, so that a test can let the script write into it.
func newCheckout(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skipf("the script needs bash: %v", err)
	}
	dir := t.TempDir()
	for _, name := range []string{"credentials.example.env", filepath.Join("scripts", "configure-credentials.sh")} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatalf("os.ReadFile(%q) = %v", name, err)
		}
		target := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatalf("os.MkdirAll(%q) = %v", filepath.Dir(target), err)
		}
		if err := os.WriteFile(target, data, 0o755); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v", target, err)
		}
	}
	return dir
}

// configure runs the script of the checkout in dir with input as what the
// user types. Only a script that cannot be started is an error.
func configure(dir, input string, args ...string) (scriptRun, error) {
	script := filepath.Join(dir, "scripts", "configure-credentials.sh")
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	run := scriptRun{Status: cmd.ProcessState.ExitCode(), Output: output.String()}
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		return run, err
	}
	return run, nil
}

func TestConfigureCredentialsWritesWhatTheBackendReads(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  geofox.Credentials
	}{
		{
			name:  "plain values",
			input: "application\nsecret\n",
			want:  geofox.Credentials{User: "application", Password: "secret"},
		},
		{
			name:  "characters that a shell or an env file could mangle",
			input: "app id\npass word$HOME`id`\"'\\n#=%s&|;\n",
			want:  geofox.Credentials{User: "app id", Password: "pass word$HOME`id`\"'\\n#=%s&|;"},
		},
		{
			name:  "text outside ASCII",
			input: "Anwendung-Ä\nPaßwört–€\n",
			want:  geofox.Credentials{User: "Anwendung-Ä", Password: "Paßwört–€"},
		},
		{
			name:  "user is trimmed, empty answers are asked again",
			input: "\n   \n  application  \n\nsecret\n",
			want:  geofox.Credentials{User: "application", Password: "secret"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := newCheckout(t)

			run, err := configure(dir, test.input)
			if err != nil {
				t.Fatalf("configure() = %v", err)
			}
			if run.Status != 0 {
				t.Fatalf("configure() exit status = %d, want 0; output:\n%s", run.Status, run.Output)
			}

			path := filepath.Join(dir, "data", "credentials.env")
			got, err := geofox.LoadCredentials(path, nil)
			if err != nil {
				t.Fatalf("geofox.LoadCredentials(%q) = %v", path, err)
			}
			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("credentials read back by the backend (-want +got):\n%s", diff)
			}
			if strings.Contains(run.Output, test.want.Password) {
				t.Errorf("the script printed the password:\n%s", run.Output)
			}
		})
	}
}

func TestConfigureCredentialsKeepsTheFilesPrivate(t *testing.T) {
	dir := newCheckout(t)

	run, err := configure(dir, "application\nsecret\n")
	if err != nil {
		t.Fatalf("configure() = %v", err)
	}
	if run.Status != 0 {
		t.Fatalf("configure() exit status = %d, want 0; output:\n%s", run.Status, run.Output)
	}

	for name, want := range map[string]fs.FileMode{
		"data":                                   0o700,
		filepath.Join("data", "credentials.env"): 0o600,
	} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("os.Stat(%q) = %v", name, err)
			continue
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %v, want %v", name, got, want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatalf("os.ReadDir(data) = %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("data holds %d entries, want only credentials.env", len(entries))
	}
}

func TestConfigureCredentialsReplacesOnlyOnRequest(t *testing.T) {
	dir := newCheckout(t)
	path := filepath.Join(dir, "data", "credentials.env")
	steps := []struct {
		name  string
		input string
		args  []string
		want  geofox.Credentials
	}{
		{
			name:  "first run",
			input: "first\nfirst-secret\n",
			want:  geofox.Credentials{User: "first", Password: "first-secret"},
		},
		{
			name:  "complete credentials stay",
			input: "second\nsecond-secret\n",
			want:  geofox.Credentials{User: "first", Password: "first-secret"},
		},
		{
			name:  "force replaces them",
			input: "third\nthird-secret\n",
			args:  []string{"--force"},
			want:  geofox.Credentials{User: "third", Password: "third-secret"},
		},
	}
	for _, step := range steps {
		run, err := configure(dir, step.input, step.args...)
		if err != nil {
			t.Fatalf("%s: configure() = %v", step.name, err)
		}
		if run.Status != 0 {
			t.Fatalf("%s: exit status = %d, want 0; output:\n%s", step.name, run.Status, run.Output)
		}
		got, err := geofox.LoadCredentials(path, nil)
		if err != nil {
			t.Fatalf("%s: geofox.LoadCredentials(%q) = %v", step.name, path, err)
		}
		if diff := cmp.Diff(step.want, got); diff != "" {
			t.Errorf("%s: credentials (-want +got):\n%s", step.name, diff)
		}
	}
}

func TestConfigureCredentialsFillsInACopiedTemplate(t *testing.T) {
	dir := newCheckout(t)
	template, err := os.ReadFile(filepath.Join(dir, "credentials.example.env"))
	if err != nil {
		t.Fatalf("read the template: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatalf("os.Mkdir(data) = %v", err)
	}
	path := filepath.Join(dir, "data", "credentials.env")
	if err := os.WriteFile(path, template, 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}

	run, err := configure(dir, "application\nsecret\n")
	if err != nil {
		t.Fatalf("configure() = %v", err)
	}
	if run.Status != 0 {
		t.Fatalf("configure() exit status = %d, want 0; output:\n%s", run.Status, run.Output)
	}

	got, err := geofox.LoadCredentials(path, nil)
	if err != nil {
		t.Fatalf("geofox.LoadCredentials(%q) = %v", path, err)
	}
	want := geofox.Credentials{User: "application", Password: "secret"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("credentials after filling in placeholders (-want +got):\n%s", diff)
	}
}

func TestConfigureCredentialsRejectsWhatWouldNotReadBack(t *testing.T) {
	tests := []struct {
		name  string
		input string
		args  []string
		want  string // part of the message
	}{
		{name: "password starts with a space", input: "application\n secret\n", want: "Leerzeichen"},
		{name: "password ends with a space", input: "application\nsecret \n", want: "Leerzeichen"},
		{name: "password in double quotes", input: "application\n\"secret\"\n", want: "Anführungszeichen"},
		{name: "password in single quotes", input: "application\n'secret'\n", want: "Anführungszeichen"},
		{name: "carriage return", input: "application\nsecret\r\n", want: "Zeilenumbruch"},
		{name: "input ends early", input: "application\n", want: "abgebrochen"},
		{name: "unknown option", args: []string{"--overwrite"}, want: "Unbekannte Option"},
		{name: "too many arguments", args: []string{"--force", "--force"}, want: "Zu viele Argumente"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := newCheckout(t)
			if run, err := configure(dir, "kept\nkept-secret\n"); err != nil || run.Status != 0 {
				t.Fatalf("first configure() = %+v, %v", run, err)
			}
			path := filepath.Join(dir, "data", "credentials.env")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", path, err)
			}
			args := test.args
			if len(args) == 0 {
				args = []string{"--force"}
			}

			run, err := configure(dir, test.input, args...)
			if err != nil {
				t.Fatalf("configure() = %v", err)
			}

			if run.Status == 0 || !strings.Contains(run.Output, test.want) {
				t.Errorf("configure() = status %d, output %q; want a failure that mentions %q", run.Status, run.Output, test.want)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", path, err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("a rejected run changed %s", path)
			}
			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil {
				t.Fatalf("os.ReadDir = %v", err)
			}
			if len(entries) != 1 {
				t.Errorf("a rejected run left %d entries in data, want only credentials.env", len(entries))
			}
		})
	}
}
