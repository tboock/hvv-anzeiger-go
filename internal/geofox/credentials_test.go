package geofox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSaveCredentials(t *testing.T) {
	incomplete := &failure{Message: "Geofox-Anwendungs-ID und Passwort müssen ausgefüllt sein", Kind: "validation"}
	lineBreak := &failure{Message: "Geofox-Zugangsdaten dürfen keine Zeilenumbrüche enthalten", Kind: "validation"}
	tests := []struct {
		name        string
		credentials Credentials
		wantFile    string
		want        *failure
	}{
		{
			name:        "plain values",
			credentials: Credentials{User: "app-id", Password: "p4ss w0rd"},
			wantFile:    "GEOFOX_USER=app-id\nGEOFOX_PASSWORD=p4ss w0rd\n",
		},
		{
			name:        "user is trimmed, password kept",
			credentials: Credentials{User: "  app-id\t", Password: " \"quoted\" $HOME "},
			wantFile:    "GEOFOX_USER=app-id\nGEOFOX_PASSWORD= \"quoted\" $HOME \n",
		},
		{name: "user missing", credentials: Credentials{Password: "secret"}, want: incomplete},
		{name: "user blank", credentials: Credentials{User: " \t ", Password: "secret"}, want: incomplete},
		{name: "password missing", credentials: Credentials{User: "app-id"}, want: incomplete},
		{name: "line feed in user", credentials: Credentials{User: "app\nid", Password: "secret"}, want: lineBreak},
		{name: "carriage return in password", credentials: Credentials{User: "app-id", Password: "sec\rret"}, want: lineBreak},
		{name: "NUL in password", credentials: Credentials{User: "app-id", Password: "sec\x00ret"}, want: lineBreak},
		{name: "line feed around user", credentials: Credentials{User: "app-id\n", Password: "secret"}, want: lineBreak},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentials.env")

			err := SaveCredentials(path, test.credentials)

			if diff := cmp.Diff(test.want, failureOf(err)); diff != "" {
				t.Fatalf("SaveCredentials(%+v) error (-want +got):\n%s", test.credentials, diff)
			}
			if test.want != nil {
				if _, err := os.Stat(path); err == nil {
					t.Errorf("SaveCredentials(%+v) wrote a file despite the error", test.credentials)
				}
				return
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", path, err)
			}
			if string(got) != test.wantFile {
				t.Errorf("file content = %q, want %q", got, test.wantFile)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("os.Stat(%q) = %v", path, err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Errorf("file mode = %v, want -rw-------", mode)
			}
		})
	}
}

func TestSavedCredentialsLoadAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.env")
	want := Credentials{User: "app-id", Password: "p=ss'w\"ord #1"}
	if err := SaveCredentials(path, want); err != nil {
		t.Fatalf("SaveCredentials() = %v, want nil", err)
	}
	got, err := LoadCredentials(path, nil)
	if err != nil {
		t.Fatalf("LoadCredentials() = %v, want nil", err)
	}
	if got != want {
		t.Errorf("LoadCredentials() = %+v, want %+v", got, want)
	}
}

func TestSaveCredentialsReportsWriteFailures(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", blocker, err)
	}
	err := SaveCredentials(filepath.Join(blocker, "credentials.env"), Credentials{User: "app-id", Password: "secret"})
	if err == nil {
		t.Error("SaveCredentials() below a regular file = nil, want an error")
	}
}

func TestLoadCredentials(t *testing.T) {
	var cases []struct {
		Name    string            `json:"name"`
		Content *string           `json:"content"` // nil if there is no file
		Env     map[string]string `json:"env"`
		Want    struct {
			User     string `json:"user"`
			Password string `json:"password"`
		} `json:"want"`
	}
	readTestdata(t, "credentials.json", &cases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentials.env")
			if c.Content != nil {
				if err := os.WriteFile(path, []byte(*c.Content), 0o600); err != nil {
					t.Fatalf("os.WriteFile(%q) = %v", path, err)
				}
			}

			got, err := LoadCredentials(path, func(key string) string { return c.Env[key] })
			if err != nil {
				t.Fatalf("LoadCredentials(%q) = %v", path, err)
			}
			want := Credentials{User: c.Want.User, Password: c.Want.Password}
			if got != want {
				t.Errorf("LoadCredentials(%q) = %+v, want %+v", path, got, want)
			}
		})
	}
}

func TestLoadCredentialsWithoutAUsableFile(t *testing.T) {
	env := func(key string) string {
		return map[string]string{"GEOFOX_USER": "env-user", "GEOFOX_PASSWORD": "env-password"}[key]
	}
	fromEnv := Credentials{User: "env-user", Password: "env-password"}
	dir := t.TempDir()

	t.Run("directory", func(t *testing.T) {
		got, err := LoadCredentials(dir, env)
		if err != nil || got != fromEnv {
			t.Errorf("LoadCredentials(directory) = %+v, %v; want the environment's values", got, err)
		}
	})
	t.Run("missing file and no environment", func(t *testing.T) {
		got, err := LoadCredentials(filepath.Join(dir, "missing.env"), nil)
		if err != nil || got != (Credentials{}) {
			t.Errorf("LoadCredentials(missing, nil) = %+v, %v; want empty credentials", got, err)
		}
	})
	t.Run("path below a regular file", func(t *testing.T) {
		blocker := filepath.Join(dir, "blocker")
		if err := os.WriteFile(blocker, nil, 0o600); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v", blocker, err)
		}
		if _, err := LoadCredentials(filepath.Join(blocker, "credentials.env"), env); err == nil {
			t.Error("LoadCredentials(below a file) = nil, want an error")
		}
	})
	t.Run("too large", func(t *testing.T) {
		path := filepath.Join(dir, "large.env")
		if err := os.WriteFile(path, []byte(strings.Repeat("#", maxCredentialsBytes+1)), 0o600); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v", path, err)
		}
		if _, err := LoadCredentials(path, env); err == nil {
			t.Error("LoadCredentials(oversized) = nil, want an error")
		}
	})
	t.Run("not UTF-8", func(t *testing.T) {
		path := filepath.Join(dir, "latin1.env")
		if err := os.WriteFile(path, []byte("GEOFOX_USER=\xfcser\n"), 0o600); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v", path, err)
		}
		if _, err := LoadCredentials(path, env); err == nil {
			t.Error("LoadCredentials(Latin-1) = nil, want an error")
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every file")
		}
		path := filepath.Join(dir, "secret.env")
		if err := os.WriteFile(path, []byte("GEOFOX_USER=user\n"), 0o000); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v", path, err)
		}
		if _, err := LoadCredentials(path, env); err == nil {
			t.Error("LoadCredentials(unreadable) = nil, want an error")
		}
	})
}
