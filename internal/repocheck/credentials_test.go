package repocheck

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

func TestCredentialsTemplateIsReadableAndHoldsNoSecrets(t *testing.T) {
	path := filepath.Join("..", "..", "credentials.example.env")

	got, err := geofox.LoadCredentials(path, nil)

	if err != nil {
		t.Fatalf("geofox.LoadCredentials(%q) = %v", path, err)
	}
	want := geofox.Credentials{
		User:     "REPLACE_WITH_GEOFOX_APPLICATION_ID",
		Password: "REPLACE_WITH_GEOFOX_PASSWORD",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("geofox.LoadCredentials(%q) (-want +got):\n%s", path, diff)
	}
	for _, value := range []string{got.User, got.Password} {
		if !strings.HasPrefix(value, "REPLACE_WITH_") {
			t.Errorf("template value %q is not a placeholder", value)
		}
	}
}
