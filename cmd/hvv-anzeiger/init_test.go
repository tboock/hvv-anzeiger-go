package main

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// weakHash returns a hash of password in the format of webauth.HashPassword,
// but with a single iteration, so that tests need not wait for the real work.
func weakHash(t *testing.T, password string) string {
	t.Helper()
	salt := []byte("0123456789abcdef")
	key, err := pbkdf2.Key(sha256.New, password, salt, 1, sha256.Size)
	if err != nil {
		t.Fatalf("pbkdf2.Key() = %v", err)
	}
	return "pbkdf2-sha256$1$" + base64.URLEncoding.EncodeToString(salt) + "$" + base64.URLEncoding.EncodeToString(key)
}

func TestInitCreatesAccessFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "web.env")

	got := invoke(nil, "init", "--web_env", path)

	want := result{Stdout: "Zugangsdatei angelegt: " + path + "\n" +
		"Benutzername: hvv-anzeiger\n" +
		"Erstpasswort: hvv-anzeiger (muss bei der ersten Anmeldung geändert werden)\n" +
		"CYD-Schlüssel: neu erzeugt (Anzeige mit --show_device_token)\n"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("init (-want +got):\n%s", diff)
	}

	settings, err := webauth.LoadSettings(path)
	if err != nil {
		t.Fatalf("webauth.LoadSettings(%q) = %v", path, err)
	}
	if !webauth.VerifyPassword(webauth.InitialPassword, settings.PasswordHash) {
		t.Errorf("stored hash does not match the initial password")
	}
	if !settings.MustChange {
		t.Errorf("MustChange = false, want the initial password to be temporary")
	}
	if len(settings.DeviceToken) != 43 {
		t.Errorf("device token has %d characters, want 43", len(settings.DeviceToken))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
		t.Errorf("file mode = %v, want %v", got, want)
	}
}

func TestInitIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web.env")
	if first := invoke(nil, "init", "--web_env", path); first.Status != 0 {
		t.Fatalf("first init: status %d, stderr %q", first.Status, first.Stderr)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}

	got := invoke(nil, "init", "--web_env", path)

	want := result{Stdout: "Zugangsdatei unverändert: " + path + "\n" +
		"Benutzername: hvv-anzeiger\n" +
		"Erstpasswort: hvv-anzeiger (muss bei der ersten Anmeldung geändert werden)\n" +
		"CYD-Schlüssel: vorhanden (Anzeige mit --show_device_token)\n"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("second init (-want +got):\n%s", diff)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if string(after) != string(before) {
		t.Errorf("second init rewrote the file:\nbefore: %q\nafter:  %q", before, after)
	}
}

func TestInitCompletesExistingFile(t *testing.T) {
	const token = "existing-token-0123456789abcdefghijklmnopqrs"
	individual := weakHash(t, "ein eigenes Passwort")
	initial := weakHash(t, webauth.InitialPassword)

	tests := []struct {
		name    string
		content string // of the existing web.env
		// What init reports.
		wantState    string
		wantPassword string
		wantToken    string
		// What the file holds afterwards. An empty wantHash stands for a new
		// hash of the initial password.
		wantHash       string
		wantMustChange bool
		wantSameToken  bool
	}{
		{
			name:         "complete with individual password",
			content:      "HVV_WEB_PASSWORD_HASH=\"" + individual + "\"\nHVV_WEB_PASSWORD_MUST_CHANGE=\"0\"\nHVV_ESPHOME_API_TOKEN=\"" + token + "\"\n",
			wantState:    "unverändert",
			wantPassword: "Webpasswort: bereits individuell gesetzt, bleibt unverändert",
			wantToken:    "CYD-Schlüssel: vorhanden (Anzeige mit --show_device_token)",
			wantHash:     individual, wantSameToken: true,
		},
		{
			name:         "individual password without token",
			content:      "HVV_WEB_PASSWORD_HASH=\"" + individual + "\"\nHVV_WEB_PASSWORD_MUST_CHANGE=\"0\"\n",
			wantState:    "ergänzt",
			wantPassword: "Webpasswort: bereits individuell gesetzt, bleibt unverändert",
			wantToken:    "CYD-Schlüssel: neu erzeugt (Anzeige mit --show_device_token)",
			wantHash:     individual,
		},
		{
			name:         "initial password without the obligation to change it",
			content:      "HVV_WEB_PASSWORD_HASH=\"" + initial + "\"\nHVV_ESPHOME_API_TOKEN=\"" + token + "\"\n",
			wantState:    "ergänzt",
			wantPassword: "Erstpasswort: hvv-anzeiger (muss bei der ersten Anmeldung geändert werden)",
			wantToken:    "CYD-Schlüssel: vorhanden (Anzeige mit --show_device_token)",
			wantHash:     initial, wantMustChange: true, wantSameToken: true,
		},
		{
			name:         "individual password that must be changed",
			content:      "HVV_WEB_PASSWORD_HASH=\"" + individual + "\"\nHVV_WEB_PASSWORD_MUST_CHANGE=\"1\"\nHVV_ESPHOME_API_TOKEN=\"" + token + "\"\n",
			wantState:    "unverändert",
			wantPassword: "Webpasswort: bereits gesetzt, muss bei der nächsten Anmeldung geändert werden",
			wantToken:    "CYD-Schlüssel: vorhanden (Anzeige mit --show_device_token)",
			wantHash:     individual, wantMustChange: true, wantSameToken: true,
		},
		{
			name:           "token without password",
			content:        "HVV_ESPHOME_API_TOKEN=\"" + token + "\"\n",
			wantState:      "ergänzt",
			wantPassword:   "Erstpasswort: hvv-anzeiger (muss bei der ersten Anmeldung geändert werden)",
			wantToken:      "CYD-Schlüssel: vorhanden (Anzeige mit --show_device_token)",
			wantMustChange: true, wantSameToken: true,
		},
		{
			name:           "empty file",
			content:        "",
			wantState:      "ergänzt",
			wantPassword:   "Erstpasswort: hvv-anzeiger (muss bei der ersten Anmeldung geändert werden)",
			wantToken:      "CYD-Schlüssel: neu erzeugt (Anzeige mit --show_device_token)",
			wantMustChange: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "web.env")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatalf("os.WriteFile(%q) = %v", path, err)
			}

			got := invoke(nil, "init", "--web_env", path)

			want := result{Stdout: "Zugangsdatei " + test.wantState + ": " + path + "\n" +
				"Benutzername: hvv-anzeiger\n" +
				test.wantPassword + "\n" +
				test.wantToken + "\n"}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("init (-want +got):\n%s", diff)
			}

			settings, err := webauth.LoadSettings(path)
			if err != nil {
				t.Fatalf("webauth.LoadSettings(%q) = %v", path, err)
			}
			if test.wantHash != "" && settings.PasswordHash != test.wantHash {
				t.Errorf("password hash = %q, want it kept as %q", settings.PasswordHash, test.wantHash)
			}
			if test.wantHash == "" && !webauth.VerifyPassword(webauth.InitialPassword, settings.PasswordHash) {
				t.Errorf("password hash %q does not match the initial password", settings.PasswordHash)
			}
			if settings.MustChange != test.wantMustChange {
				t.Errorf("MustChange = %t, want %t", settings.MustChange, test.wantMustChange)
			}
			if test.wantSameToken && settings.DeviceToken != token {
				t.Errorf("device token = %q, want it kept as %q", settings.DeviceToken, token)
			}
			if !test.wantSameToken && len(settings.DeviceToken) != 43 {
				t.Errorf("device token %q has %d characters, want a new one with 43", settings.DeviceToken, len(settings.DeviceToken))
			}
			if test.wantState == "unverändert" {
				after, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("os.ReadFile(%q) = %v", path, err)
				}
				if string(after) != test.content {
					t.Errorf("file was rewritten:\nbefore: %q\nafter:  %q", test.content, after)
				}
			}
		})
	}
}

func TestInitShowsDeviceTokenOnlyOnRequest(t *testing.T) {
	const token = "existing-token-0123456789abcdefghijklmnopqrs"
	hash := weakHash(t, "ein eigenes Passwort")
	path := filepath.Join(t.TempDir(), "web.env")
	saved := webauth.Settings{PasswordHash: hash, DeviceToken: token}
	if err := saved.Save(path); err != nil {
		t.Fatalf("Settings.Save(%q) = %v", path, err)
	}

	silent := invoke(nil, "init", "--web_env", path)
	if output := silent.Stdout + silent.Stderr; strings.Contains(output, token) || strings.Contains(output, hash) {
		t.Errorf("init printed a secret without being asked:\n%s", output)
	}

	shown := invoke(nil, "init", "--web_env", path, "--show_device_token")
	if !strings.Contains(shown.Stdout, "CYD-Schlüssel: "+token+"\n") {
		t.Errorf("init --show_device_token = %q, want the line with the token", shown.Stdout)
	}
	if strings.Contains(shown.Stdout+shown.Stderr, hash) {
		t.Errorf("init --show_device_token printed the password hash:\n%s", shown.Stdout+shown.Stderr)
	}
}

func TestInitTakesPathFromEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "from-environment.env")
	hash := weakHash(t, "ein eigenes Passwort")
	saved := webauth.Settings{PasswordHash: hash, DeviceToken: "existing-token-0123456789abcdefghijklmnopqrs"}
	if err := saved.Save(path); err != nil {
		t.Fatalf("Settings.Save(%q) = %v", path, err)
	}

	got := invoke(map[string]string{"HVV_WEB_ENV_FILE": path}, "init")

	if got.Status != 0 || !strings.HasPrefix(got.Stdout, "Zugangsdatei unverändert: "+path+"\n") {
		t.Errorf("init with HVV_WEB_ENV_FILE=%s: status %d, stdout %q, want the file found", path, got.Status, got.Stdout)
	}
}

func TestInitLeavesUnreadableFileAlone(t *testing.T) {
	dir := t.TempDir()
	hash := weakHash(t, "ein eigenes Passwort")
	duplicate := filepath.Join(dir, "duplicate.env")
	content := "HVV_WEB_PASSWORD_HASH=\"" + hash + "\"\nHVV_WEB_PASSWORD_HASH=\"" + hash + "\"\n"
	if err := os.WriteFile(duplicate, []byte(content), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", duplicate, err)
	}

	got := invoke(nil, "init", "--web_env", duplicate)

	want := result{
		Status: 2,
		Stderr: "Zugangsdatei " + duplicate + " kann nicht gelesen werden: Web-EnvironmentFile enthält HVV_WEB_PASSWORD_HASH mehrfach\n",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("init on a file with a repeated key (-want +got):\n%s", diff)
	}
	after, err := os.ReadFile(duplicate)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", duplicate, err)
	}
	if string(after) != content {
		t.Errorf("init changed the file it could not read: %q", after)
	}

	// A directory in place of the file cannot be read either.
	got = invoke(nil, "init", "--web_env", dir)
	if got.Status != 2 || !strings.HasPrefix(got.Stderr, "Zugangsdatei "+dir+" kann nicht gelesen werden: ") {
		t.Errorf("init on a directory: status %d, stderr %q, want status 2 and the reason", got.Status, got.Stderr)
	}
}

func TestInitReportsFileThatCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "readonly")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatalf("os.Mkdir(%q) = %v", dir, err)
	}
	path := filepath.Join(dir, "web.env")

	got := invoke(nil, "init", "--web_env", path)

	if got.Status != 2 || !strings.HasPrefix(got.Stderr, "Zugangsdatei "+path+" kann nicht geschrieben werden: ") {
		t.Errorf("init in a read-only directory: status %d, stderr %q, want status 2 and the reason", got.Status, got.Stderr)
	}
	if got.Stdout != "" {
		t.Errorf("stdout = %q, want nothing after a failure", got.Stdout)
	}
}
