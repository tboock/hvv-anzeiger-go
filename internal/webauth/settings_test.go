package webauth

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	for _, test := range loadCases(t).Environment {
		t.Run(test.Name, func(t *testing.T) {
			path := filepath.Join(dir, "web.env")
			if err := os.WriteFile(path, test.content(t), 0o600); err != nil {
				t.Fatalf("os.WriteFile(%q) = %v", path, err)
			}

			got, err := LoadSettings(path)

			if test.Error != nil {
				if err == nil {
					t.Fatalf("LoadSettings() = %+v, want the error %q", got, *test.Error)
				}
				if err.Error() != *test.Error {
					t.Errorf("LoadSettings() error = %q, want %q", err, *test.Error)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadSettings() = %v, want nil", err)
			}
			want := Settings{
				PasswordHash: test.Values[keyPasswordHash],
				MustChange:   test.Values[keyMustChange] == "1",
				DeviceToken:  test.Values[keyDeviceToken],
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("LoadSettings() differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLoadSettingsWithoutFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "web.env")

	got, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings(%q) = %v, want nil for a missing file", path, err)
	}
	if got != (Settings{}) {
		t.Errorf("LoadSettings(%q) = %+v, want the zero Settings", path, got)
	}
}

func TestLoadSettingsFollowsSymbolicLink(t *testing.T) {
	// Container platforms mount secrets as symbolic links.
	dir := t.TempDir()
	target := filepath.Join(dir, "secret")
	if err := os.WriteFile(target, []byte("HVV_ESPHOME_API_TOKEN=token\n"), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", target, err)
	}
	link := filepath.Join(dir, "web.env")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("os.Symlink = %v", err)
	}

	got, err := LoadSettings(link)
	if err != nil {
		t.Fatalf("LoadSettings(%q) = %v, want nil", link, err)
	}
	if want := (Settings{DeviceToken: "token"}); got != want {
		t.Errorf("LoadSettings(%q) = %+v, want %+v", link, got, want)
	}
}

func TestLoadSettingsReportsUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "web.env")
	if err := os.WriteFile(locked, []byte("HVV_ESPHOME_API_TOKEN=token\n"), 0o000); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", locked, err)
	}

	tests := []struct {
		name string
		path string
	}{
		{name: "directory", path: dir}, // can be opened but not read as a file
		{name: "file without read permission", path: locked},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if os.Geteuid() == 0 && test.path == locked {
				t.Skip("root ignores file permissions")
			}
			if got, err := LoadSettings(test.path); err == nil {
				t.Errorf("LoadSettings(%q) = %+v, want an error", test.path, got)
			}
		})
	}
}

func TestSave(t *testing.T) {
	tests := []struct {
		name     string
		settings Settings
		want     string
	}{
		{
			name:     "new installation",
			settings: Settings{PasswordHash: "pbkdf2-sha256$600000$c2FsdA==$ZGlnZXN0", MustChange: true, DeviceToken: "device-token"},
			want: `HVV_WEB_PASSWORD_HASH="pbkdf2-sha256$600000$c2FsdA==$ZGlnZXN0"
HVV_WEB_PASSWORD_MUST_CHANGE="1"
HVV_ESPHOME_API_TOKEN="device-token"
`,
		},
		{
			name:     "without device token",
			settings: Settings{PasswordHash: "hash"},
			want: `HVV_WEB_PASSWORD_HASH="hash"
HVV_WEB_PASSWORD_MUST_CHANGE="0"
`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "web.env")

			if err := test.settings.Save(path); err != nil {
				t.Fatalf("Save(%q) = %v, want nil", path, err)
			}

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", path, err)
			}
			if diff := cmp.Diff(test.want, string(got)); diff != "" {
				t.Errorf("Save(%q) wrote an unexpected file (-want +got):\n%s", path, diff)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("os.Stat(%q) = %v", path, err)
			}
			if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
				t.Errorf("file mode = %v, want %v", got, want)
			}
		})
	}
}

// TestSaveReproducesLoadedFile loads every file that a password change
// leaves behind and saves it again: the bytes must not change.
func TestSaveReproducesLoadedFile(t *testing.T) {
	dir := t.TempDir()
	for _, test := range loadCases(t).Saved {
		t.Run(test.Name, func(t *testing.T) {
			original := filepath.Join(dir, "original.env")
			if err := os.WriteFile(original, []byte(test.File), 0o600); err != nil {
				t.Fatalf("os.WriteFile(%q) = %v", original, err)
			}
			settings, err := LoadSettings(original)
			if err != nil {
				t.Fatalf("LoadSettings(%q) = %v, want nil", original, err)
			}
			if settings.PasswordHash != test.Encoded || settings.MustChange {
				t.Errorf("LoadSettings() = %+v, want the hash %q and no obligation to change", settings, test.Encoded)
			}

			copied := filepath.Join(dir, "copy.env")
			if err := settings.Save(copied); err != nil {
				t.Fatalf("Save(%q) = %v, want nil", copied, err)
			}
			got, err := os.ReadFile(copied)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", copied, err)
			}
			if diff := cmp.Diff(test.File, string(got)); diff != "" {
				t.Errorf("Save(%q) differs from the loaded file (-want +got):\n%s", copied, diff)
			}
		})
	}
}

func TestSaveThenLoadReturnsSameSettings(t *testing.T) {
	tokens := []string{
		"plain-token",
		"  spaces around  ",
		`"double quoted"`,
		`'single quoted'`,
		`"`,
		`quote " inside`,
		`back\slash and $dollar and #hash = equals`,
		"tökén-🔒",
		"nul\x00inside",
		"zero\u200bwidth",
	}
	dir := t.TempDir()
	for _, token := range tokens {
		for _, mustChange := range []bool{false, true} {
			want := Settings{PasswordHash: "pbkdf2-sha256$600000$c2FsdA==$ZGlnZXN0", MustChange: mustChange, DeviceToken: token}
			path := filepath.Join(dir, "web.env")

			if err := want.Save(path); err != nil {
				t.Errorf("%+v.Save() = %v, want nil", want, err)
				continue
			}
			got, err := LoadSettings(path)
			if err != nil {
				t.Errorf("LoadSettings() after saving %+v = %v, want nil", want, err)
				continue
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("settings changed between Save and LoadSettings (-saved +loaded):\n%s", diff)
			}
		}
	}
}

func TestSaveRefusesWhatCannotBeLoaded(t *testing.T) {
	tests := []struct {
		name     string
		settings Settings
	}{
		{name: "no password hash", settings: Settings{DeviceToken: "token"}},
		{name: "line feed in hash", settings: Settings{PasswordHash: "ha\nsh"}},
		{name: "carriage return in token", settings: Settings{PasswordHash: "hash", DeviceToken: "to\rken"}},
		{name: "line separator in token", settings: Settings{PasswordHash: "hash", DeviceToken: "to\u2028ken"}},
		{name: "form feed in token", settings: Settings{PasswordHash: "hash", DeviceToken: "to\fken"}},
		{name: "invalid UTF-8 in token", settings: Settings{PasswordHash: "hash", DeviceToken: "to\xffken"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "web.env")
			const previous = "HVV_WEB_PASSWORD_HASH=previous\n"
			if err := os.WriteFile(path, []byte(previous), 0o600); err != nil {
				t.Fatalf("os.WriteFile(%q) = %v", path, err)
			}

			if err := test.settings.Save(path); err == nil {
				t.Errorf("%+v.Save() = nil, want an error", test.settings)
			}

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", path, err)
			}
			if string(got) != previous {
				t.Errorf("file after refused Save = %q, want it unchanged", got)
			}
		})
	}
}

func TestSaveReportsWriteFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", blocker, err)
	}
	path := filepath.Join(blocker, "web.env") // the parent is a file

	if err := (Settings{PasswordHash: "hash"}).Save(path); err == nil {
		t.Errorf("Save(%q) = nil, want an error", path)
	}
}

func TestStoredDeviceTokenLimitsFileSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web.env")
	if err := os.WriteFile(path, []byte(strings.Repeat("#", maxSettingsChars+1)), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}

	if token, err := storedDeviceToken(path); err == nil {
		t.Errorf("storedDeviceToken(%q) = %q, want an error for an oversized file", path, token)
	}
}
