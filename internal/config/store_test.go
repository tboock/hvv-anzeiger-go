package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// changed returns the example configuration with another refresh interval.
func changed(t *testing.T, refreshSeconds int) *Config {
	t.Helper()
	config := exampleConfig(t)
	config.API.RefreshSeconds = refreshSeconds
	return config
}

// backupPayload returns the configuration bytes saved in a backup.
func backupPayload(t *testing.T, store *Store, name string) []byte {
	t.Helper()
	_, payload, err := store.snapshot(name)
	if err != nil {
		t.Fatalf("snapshot(%q) = %v", name, err)
	}
	return payload
}

func TestNewStoreDerivesBackupDirectory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temporary directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "var"), 0o700); err != nil {
		t.Fatalf("create var directory: %v", err)
	}
	other := "config-backups-" + Revision([]byte("other.json"))[:12]
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "next to the application", path: filepath.Join(dir, "config.json"), want: filepath.Join(dir, "var", "config-backups")},
		{name: "inside var", path: filepath.Join(dir, "var", "config.json"), want: filepath.Join(dir, "var", "config-backups")},
		{name: "other file name", path: filepath.Join(dir, "other.json"), want: filepath.Join(dir, "var", other)},
		{name: "missing directory", path: filepath.Join(dir, "missing", "config.json"), want: filepath.Join(dir, "missing", "var", "config-backups")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, err := NewStore(test.path, StoreOptions{})
			if err != nil {
				t.Fatalf("NewStore(%q) = %v", test.path, err)
			}
			if got := store.BackupDir(); got != test.want {
				t.Errorf("NewStore(%q).BackupDir() = %q, want %q", test.path, got, test.want)
			}
			if got := store.Path(); got != test.path {
				t.Errorf("NewStore(%q).Path() = %q, want the path unchanged", test.path, got)
			}
		})
	}
}

func TestStoreFollowsConfigurationAlias(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temporary directory: %v", err)
	}
	target := filepath.Join(dir, "var", "config.json")
	if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
		t.Fatalf("create var directory: %v", err)
	}
	writeFile(t, target, exampleFile(t))
	alias := filepath.Join(dir, "config.json")
	if err := os.Symlink(filepath.Join("var", "config.json"), alias); err != nil {
		t.Fatalf("create alias: %v", err)
	}
	store, err := NewStore(alias, StoreOptions{})
	if err != nil {
		t.Fatalf("NewStore(%q) = %v", alias, err)
	}

	if _, err := store.Apply(changed(t, 30), ""); err != nil {
		t.Fatalf("Apply() = %v", err)
	}

	info, err := os.Lstat(alias)
	if err != nil {
		t.Fatalf("stat alias: %v", err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Apply() replaced the alias by a file, want the link kept")
	}
	config, err := Load(alias)
	if err != nil {
		t.Fatalf("Load(alias) = %v", err)
	}
	if got := config.API.RefreshSeconds; got != 30 {
		t.Errorf("refresh_seconds through the alias = %d, want 30", got)
	}
	if got, want := store.BackupDir(), filepath.Join(dir, "var", "config-backups"); got != want {
		t.Errorf("BackupDir() = %q, want %q", got, want)
	}
}

func TestPreviewIsReadOnlyAndReportsOldAndNewValues(t *testing.T) {
	original := exampleFile(t)
	store := newTestStore(t, original)
	before, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("stat configuration: %v", err)
	}
	candidate := changed(t, 30)

	preview, err := store.Preview(candidate)

	if err != nil {
		t.Fatalf("Preview() = %v, want nil", err)
	}
	encoded, err := Encode(candidate)
	if err != nil {
		t.Fatalf("Encode(candidate) = %v", err)
	}
	want := Preview{
		BaseRevision:      Revision(original),
		CandidateRevision: Revision(encoded),
		Changes:           []Change{{Field: "api.refresh_seconds", Before: 15, After: 30}},
	}
	if diff := cmp.Diff(want, preview); diff != "" {
		t.Errorf("Preview() (-want +got):\n%s", diff)
	}
	after, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("stat configuration: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) || string(readFileBytes(t, store.Path())) != string(original) {
		t.Errorf("Preview() touched the active file")
	}
	if _, err := os.Stat(store.BackupDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Preview() created the backup directory (stat error = %v)", err)
	}
}

func TestPreviewRejectsInvalidCandidateAndMissingFile(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	candidate := changed(t, 1)
	_, err := store.Preview(candidate)
	if got := messageOf(err); got != "api.refresh_seconds muss mindestens 15 sein" {
		t.Errorf("Preview(refresh 1) message = %q, want %q", got, "api.refresh_seconds muss mindestens 15 sein")
	}

	huge := exampleConfig(t)
	huge.Stations[0].Name = strings.Repeat("x", MaxBytes)
	_, err = store.Preview(huge)
	if got := messageOf(err); got != "Datei ist zu groß (höchstens 256 KiB)" {
		t.Errorf("Preview(oversized) message = %q, want %q", got, "Datei ist zu groß (höchstens 256 KiB)")
	}

	if err := os.Remove(store.Path()); err != nil {
		t.Fatalf("remove configuration: %v", err)
	}
	if _, err := store.Preview(exampleConfig(t)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Preview() without a file error = %v, want fs.ErrNotExist", err)
	}
}

func TestApplyCreatesPrivateBackupAndRestoreSavesCurrentFirst(t *testing.T) {
	original := exampleFile(t)
	store := newTestStore(t, original)
	preview, err := store.Preview(changed(t, 30))
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}

	backup, err := store.Apply(changed(t, 30), preview.BaseRevision)
	if err != nil {
		t.Fatalf("Apply() = %v, want nil", err)
	}

	if got := backupPayload(t, store, backup); string(got) != string(original) {
		t.Errorf("backup does not hold the previous file content:\n%s", cmp.Diff(string(original), string(got)))
	}
	if got := readRecord(t, store, backup).ProducerVersion; got != "0.1.0-test" {
		t.Errorf("backup producer_version = %q, want %q", got, "0.1.0-test")
	}
	current, revision, err := store.Current()
	if err != nil {
		t.Fatalf("Current() = %v", err)
	}
	if got := current.API.RefreshSeconds; got != 30 {
		t.Errorf("refresh_seconds after Apply() = %d, want 30", got)
	}
	if base, err := store.BaseRevision(); err != nil || base != revision {
		t.Errorf("BaseRevision() = %q, %v; want %q as returned by Current()", base, err, revision)
	}

	restore, err := store.BackupCandidate(backup)
	if err != nil {
		t.Fatalf("BackupCandidate(%q) = %v", backup, err)
	}
	second, err := store.Apply(restore, revision)
	if err != nil {
		t.Fatalf("Apply(restore) = %v", err)
	}
	restored, err := Load(store.Path())
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got := restored.API.RefreshSeconds; got != 15 {
		t.Errorf("refresh_seconds after restore = %d, want 15", got)
	}
	saved, err := Parse(backupPayload(t, store, second))
	if err != nil {
		t.Fatalf("Parse(second backup) = %v", err)
	}
	if got := saved.API.RefreshSeconds; got != 30 {
		t.Errorf("the restore saved refresh_seconds = %d first, want 30", got)
	}

	for path, want := range map[string]fs.FileMode{
		store.BackupDir():                        0o700,
		filepath.Join(store.BackupDir(), backup): 0o600,
		store.Path():                             0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %v, want %v", path, got, want)
		}
	}

	// Applying what is already active writes nothing.
	again, err := store.Apply(restore, "")
	if err != nil || again != "" {
		t.Errorf("Apply(unchanged) = %q, %v; want no backup and no error", again, err)
	}
	if names, err := store.Backups(); err != nil || len(names) != 2 {
		t.Errorf("Backups() = %v, %v; want the two backups made so far", names, err)
	}
}

func TestBackupIsWrittenAsVersionedRecord(t *testing.T) {
	original := exampleFile(t)
	store := newTestStore(t, original)

	name, err := store.Backup()

	if err != nil {
		t.Fatalf("Backup() = %v, want nil", err)
	}
	record := readRecord(t, store, name)
	want := backupRecord{
		Format:          "hvv-anzeiger-private-backup",
		SchemaVersion:   CurrentSchemaVersion,
		ProducerVersion: "0.1.0-test",
		PayloadBase64:   base64.StdEncoding.EncodeToString(original),
	}
	if diff := cmp.Diff(want, record); diff != "" {
		t.Errorf("record written by Backup() (-want +got):\n%s", diff)
	}
	got, err := store.BackupCandidate(name)
	if err != nil {
		t.Fatalf("BackupCandidate(%q) = %v, want nil", name, err)
	}
	if diff := cmp.Diff(exampleConfig(t), got); diff != "" {
		t.Errorf("BackupCandidate(%q) (-want +got):\n%s", name, diff)
	}

	// A record that claims a schema from the future is refused.
	record.SchemaVersion = 999
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("encode backup record: %v", err)
	}
	writeFile(t, filepath.Join(store.BackupDir(), name), data)
	if _, err := store.BackupCandidate(name); !errors.Is(err, ErrUnsupportedSchema) {
		t.Errorf("BackupCandidate(schema 999) error = %v, want ErrUnsupportedSchema", err)
	}
}

func TestBackupCandidateRejectsOtherSchemasAndFormats(t *testing.T) {
	const (
		unknown = "Unbekanntes Sicherungsschema; nicht angewendet"
		foreign = "Interne Sicherung hat kein unterstütztes Format"
	)
	original := exampleFile(t)
	store := newTestStore(t, original)
	if err := os.MkdirAll(store.BackupDir(), 0o700); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	exported, err := Export(exampleConfig(t))
	if err != nil {
		t.Fatalf("Export() = %v", err)
	}
	// record returns a backup of the configuration that declares version.
	record := func(version int) string {
		return fmt.Sprintf(`{"format":"hvv-anzeiger-private-backup","schema_version":%d,"producer_version":"0.1.0-test","payload_base64":%q}`,
			version, base64.StdEncoding.EncodeToString(original))
	}
	name := "backup-20260101T000000000000Z-aaaaaaaaaaaa.json"
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "next version", content: record(CurrentSchemaVersion + 1), want: unknown},
		{name: "earlier version", content: record(CurrentSchemaVersion - 1), want: unknown},
		{name: "version zero", content: record(0), want: unknown},
		{name: "configuration file without envelope", content: string(original), want: foreign},
		{name: "exported backup", content: string(exported), want: foreign},
		{name: "format is not text", content: `{"format":2,"schema_version":2,"payload_base64":""}`, want: foreign},
		{name: "empty object", content: "{}", want: foreign},
		{name: "not JSON", content: "broken-json", want: foreign},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			writeFile(t, filepath.Join(store.BackupDir(), name), []byte(test.content))

			_, err := store.BackupCandidate(name)

			if !errors.Is(err, ErrUnsupportedSchema) {
				t.Errorf("BackupCandidate() error = %v, want ErrUnsupportedSchema", err)
			}
			if got := messageOf(err); got != test.want {
				t.Errorf("BackupCandidate() message = %q, want %q", got, test.want)
			}
		})
	}

	// The record itself is read when it declares the current schema.
	writeFile(t, filepath.Join(store.BackupDir(), name), []byte(record(CurrentSchemaVersion)))
	got, err := store.BackupCandidate(name)
	if err != nil {
		t.Fatalf("BackupCandidate(current schema) = %v, want nil", err)
	}
	if diff := cmp.Diff(exampleConfig(t), got); diff != "" {
		t.Errorf("BackupCandidate(current schema) (-want +got):\n%s", diff)
	}
	if got := readFileBytes(t, store.Path()); string(got) != string(original) {
		t.Errorf("reading backups changed the active file")
	}
}

func TestApplyRejectsStaleRevisionAndInvalidCandidate(t *testing.T) {
	original := exampleFile(t)
	store := newTestStore(t, original)

	_, err := store.Apply(changed(t, 30), Revision([]byte("another revision")))
	if !errors.Is(err, ErrConflict) {
		t.Errorf("Apply(stale revision) error = %v, want ErrConflict", err)
	}
	if got := messageOf(err); got != "Konfiguration wurde inzwischen geändert; Vorschau erneut öffnen" {
		t.Errorf("Apply(stale revision) message = %q, want %q", got, "Konfiguration wurde inzwischen geändert; Vorschau erneut öffnen")
	}

	_, err = store.Apply(changed(t, 1), "")
	if got := messageOf(err); got != "api.refresh_seconds muss mindestens 15 sein" {
		t.Errorf("Apply(refresh 1) message = %q, want %q", got, "api.refresh_seconds muss mindestens 15 sein")
	}
	if errors.Is(err, ErrConflict) {
		t.Errorf("Apply(refresh 1) error wraps ErrConflict, want a plain rejection")
	}

	if got := readFileBytes(t, store.Path()); string(got) != string(original) {
		t.Errorf("a rejected change modified the active file")
	}
	if names, err := store.Backups(); err != nil || len(names) != 0 {
		t.Errorf("Backups() = %v, %v; want none after rejected changes", names, err)
	}
}

func TestConcurrentWritersWithSameRevisionCannotOverwriteEachOther(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	revision, err := store.BaseRevision()
	if err != nil {
		t.Fatalf("BaseRevision() = %v", err)
	}
	candidates := []*Config{changed(t, 30), changed(t, 60)}
	results := make([]error, len(candidates))
	var writers sync.WaitGroup
	for i, candidate := range candidates {
		writers.Go(func() {
			// Each writer has its own store, as two processes would.
			writer, err := NewStore(store.Path(), StoreOptions{})
			if err != nil {
				results[i] = err
				return
			}
			_, results[i] = writer.Apply(candidate, revision)
		})
	}
	writers.Wait()

	var applied, conflicts int
	for _, err := range results {
		switch {
		case err == nil:
			applied++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Errorf("Apply() = %v, want nil or ErrConflict", err)
		}
	}
	if applied != 1 || conflicts != 1 {
		t.Errorf("%d writers applied and %d got a conflict, want one each", applied, conflicts)
	}
	if names, err := store.Backups(); err != nil || len(names) != 1 {
		t.Errorf("Backups() = %v, %v; want exactly one", names, err)
	}
	config, _, err := store.Current()
	if err != nil {
		t.Fatalf("Current() = %v", err)
	}
	if got := config.API.RefreshSeconds; got != 30 && got != 60 {
		t.Errorf("refresh_seconds = %d, want the value of one of the writers", got)
	}
}

func TestLockTimeoutRejectsChange(t *testing.T) {
	original := exampleFile(t)
	store := newTestStore(t, original)
	holder, err := store.lock()
	if err != nil {
		t.Fatalf("lock() = %v", err)
	}
	defer holder.unlock()
	waiter, err := NewStore(store.Path(), StoreOptions{})
	if err != nil {
		t.Fatalf("NewStore() = %v", err)
	}
	waiter.lockTimeout = 120 * time.Millisecond

	_, err = waiter.Apply(changed(t, 30), "")

	if !errors.Is(err, ErrConflict) {
		t.Errorf("Apply() while locked error = %v, want ErrConflict", err)
	}
	if got := messageOf(err); got != "Konfiguration wird gerade geändert; erneut versuchen" {
		t.Errorf("Apply() while locked message = %q, want %q", got, "Konfiguration wird gerade geändert; erneut versuchen")
	}
	if _, err := waiter.Backup(); !errors.Is(err, ErrConflict) {
		t.Errorf("Backup() while locked error = %v, want ErrConflict", err)
	}
	if got := readFileBytes(t, store.Path()); string(got) != string(original) {
		t.Errorf("a change that timed out modified the active file")
	}
}

func TestBackupHistoryIsBounded(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	for i := range maxBackups + 3 {
		if _, err := store.Apply(changed(t, 15+i), ""); err != nil {
			t.Fatalf("Apply() #%d = %v", i, err)
		}
	}

	names, err := store.Backups()

	if err != nil {
		t.Fatalf("Backups() = %v", err)
	}
	if len(names) != maxBackups {
		t.Errorf("Backups() lists %d backups, want %d", len(names), maxBackups)
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] < names[i] {
			t.Errorf("Backups() not sorted newest first: %q before %q", names[i-1], names[i])
		}
	}
	// The newest backup holds the configuration before the last change.
	latest, err := Parse(backupPayload(t, store, names[0]))
	if err != nil {
		t.Fatalf("Parse(latest backup) = %v", err)
	}
	if got, want := latest.API.RefreshSeconds, 15+maxBackups+1; got != want {
		t.Errorf("latest backup has refresh_seconds = %d, want %d", got, want)
	}
}

func TestAbandonedStagingFilesAreCleanedAndCorruptCurrentCanBeRestored(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	backup, err := store.Backup()
	if err != nil {
		t.Fatalf("Backup() = %v", err)
	}
	writeFile(t, store.Path(), []byte("broken-json"))
	orphan := filepath.Join(filepath.Dir(store.Path()), ".hvv-config-abandoned.tmp")
	writeFile(t, orphan, []byte("partial"))
	orphanDir := filepath.Join(store.BackupDir(), ".hvv-config-directory.tmp")
	if err := os.Mkdir(orphanDir, 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}

	if _, _, err := store.Current(); err == nil {
		t.Errorf("Current() = nil, want the damaged file rejected")
	}
	candidate, err := store.BackupCandidate(backup)
	if err != nil {
		t.Fatalf("BackupCandidate(%q) = %v", backup, err)
	}
	preview, err := store.Preview(candidate)
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if !preview.CurrentInvalid {
		t.Errorf("Preview().CurrentInvalid = false, want true for a damaged file")
	}
	if len(preview.Changes) == 0 || preview.Changes[0].Before != nil {
		t.Errorf("Preview().Changes = %v, want every setting listed as new", preview.Changes)
	}
	damaged, err := store.Apply(candidate, preview.BaseRevision)
	if err != nil {
		t.Fatalf("Apply() = %v", err)
	}

	if _, err := Load(store.Path()); err != nil {
		t.Errorf("Load() after the repair = %v, want nil", err)
	}
	if got := backupPayload(t, store, damaged); string(got) != "broken-json" {
		t.Errorf("backup of the damaged file = %q, want its bytes kept", got)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("abandoned staging file still exists (stat error = %v)", err)
	}
	if _, err := os.Stat(orphanDir); err != nil {
		t.Errorf("a directory that merely looks like a staging file was removed: %v", err)
	}
	_, err = store.BackupCandidate(damaged)
	if got := messageOf(err); got != msgInvalidJSON {
		t.Errorf("BackupCandidate(damaged) message = %q, want %q", got, msgInvalidJSON)
	}
}

func TestBackupNamesAndRegularFileChecksPreventPathEscape(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	for _, name := range []string{
		"../config.json",
		"/etc/passwd",
		`..\config.json`,
		"credentials.env",
		"backup-other.json",
		"backup-20260101T000000000000Z-000000000000.json\n",
	} {
		_, err := store.BackupCandidate(name)
		if got := messageOf(err); got != "Ungültige Sicherungs-ID" {
			t.Errorf("%s message = %q, want %q", fmt.Sprintf("BackupCandidate(%q)", name), got, "Ungültige Sicherungs-ID")
		}
	}

	missing := "backup-20260101T000000000000Z-000000000000.json"
	if _, err := store.BackupCandidate(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("BackupCandidate(missing) error = %v, want fs.ErrNotExist", err)
	}

	directory, err := NewStore(filepath.Dir(store.Path()), StoreOptions{})
	if err != nil {
		t.Fatalf("NewStore(directory) = %v", err)
	}
	_, _, err = directory.Current()
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("Current() on a directory message = %q, want %q", got, msgNotRegular)
	}
	_, err = directory.BaseRevision()
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("BaseRevision() on a directory message = %q, want %q", got, msgNotRegular)
	}
	_, err = directory.Apply(exampleConfig(t), "")
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("Apply() on a directory message = %q, want %q", got, msgNotRegular)
	}
	_, err = directory.Backup()
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("Backup() on a directory message = %q, want %q", got, msgNotRegular)
	}
}

func TestOtherConfigurationFilesHaveSeparateBackupHistories(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	if _, err := store.Backup(); err != nil {
		t.Fatalf("Backup() = %v", err)
	}
	alternate := filepath.Join(filepath.Dir(store.Path()), "other.json")
	writeFile(t, alternate, exampleFile(t))
	other, err := NewStore(alternate, StoreOptions{})
	if err != nil {
		t.Fatalf("NewStore(%q) = %v", alternate, err)
	}

	if _, err := other.Backup(); err != nil {
		t.Fatalf("Backup() of the other file = %v", err)
	}

	if other.BackupDir() == store.BackupDir() {
		t.Errorf("both files share the backup directory %q", store.BackupDir())
	}
	for _, s := range []*Store{store, other} {
		if names, err := s.Backups(); err != nil || len(names) != 1 {
			t.Errorf("Backups() for %s = %v, %v; want exactly one", s.Path(), names, err)
		}
	}
}

func TestBackupsIgnoresForeignEntries(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	if names, err := store.Backups(); err != nil || names != nil {
		t.Errorf("Backups() without a directory = %v, %v; want none", names, err)
	}
	if err := os.MkdirAll(store.BackupDir(), 0o700); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	valid := "backup-20260101T000000000000Z-aaaaaaaaaaaa.json"
	writeFile(t, filepath.Join(store.BackupDir(), valid), []byte("{}"))
	writeFile(t, filepath.Join(store.BackupDir(), "backup-notes.json"), []byte("{}"))
	writeFile(t, filepath.Join(store.BackupDir(), ".lock"), []byte("0"))
	directory := "backup-20260102T000000000000Z-bbbbbbbbbbbb.json"
	if err := os.Mkdir(filepath.Join(store.BackupDir(), directory), 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	link := "backup-20260103T000000000000Z-cccccccccccc.json"
	if err := os.Symlink(valid, filepath.Join(store.BackupDir(), link)); err != nil {
		t.Fatalf("create link: %v", err)
	}

	names, err := store.Backups()

	if err != nil {
		t.Fatalf("Backups() = %v", err)
	}
	if diff := cmp.Diff([]string{valid}, names); diff != "" {
		t.Errorf("Backups() (-want +got):\n%s", diff)
	}
	_, err = store.BackupCandidate(link)
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("BackupCandidate(link) message = %q, want %q", got, msgNotRegular)
	}

	// A file where the directory should be is an error, not an empty list.
	blocked := newTestStore(t, exampleFile(t))
	if err := os.MkdirAll(filepath.Dir(blocked.BackupDir()), 0o700); err != nil {
		t.Fatalf("create var directory: %v", err)
	}
	writeFile(t, blocked.BackupDir(), nil)
	if names, err := blocked.Backups(); err == nil {
		t.Errorf("Backups() with a file as directory = %v, nil; want an error", names)
	}
}

func TestCorruptPrivateAndOversizedSnapshotsAreRejected(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	if err := os.MkdirAll(store.BackupDir(), 0o700); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	name := "backup-20260101T000000000000Z-aaaaaaaaaaaa.json"
	path := filepath.Join(store.BackupDir(), name)
	payload := base64.StdEncoding.EncodeToString([]byte("{}"))
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "no payload", content: `{"format":"hvv-anzeiger-private-backup"}`, want: msgCorruptSnapshot},
		{name: "payload not base64", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":"!","schema_version":2}`, want: msgCorruptSnapshot},
		{name: "payload with line break", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":"e30=\n","schema_version":2}`, want: msgCorruptSnapshot},
		{name: "payload not text", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":5,"schema_version":2}`, want: msgCorruptSnapshot},
		{name: "version is a boolean", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":"` + payload + `","schema_version":true}`, want: msgCorruptSnapshot},
		{name: "version missing", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":"` + payload + `"}`, want: msgCorruptSnapshot},
		{
			name: "payload too large",
			content: `{"format":"hvv-anzeiger-private-backup","schema_version":2,"payload_base64":"` +
				base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", MaxBytes+1))) + `"}`,
			want: msgCorruptSnapshot,
		},
		{name: "file too large", content: strings.Repeat("x", maxSnapshotBytes+1), want: "Datei ist zu groß (höchstens 512 KiB)"},
		{name: "version beyond int", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":"` + payload + `","schema_version":99999999999999999999}`, want: "Unbekanntes Sicherungsschema; nicht angewendet"},
		{name: "payload is not a configuration", content: `{"format":"hvv-anzeiger-private-backup","payload_base64":"` + payload + `","schema_version":2}`, want: msgNeedsSections},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			writeFile(t, path, []byte(test.content))
			_, err := store.BackupCandidate(name)
			if got := messageOf(err); got != test.want {
				t.Errorf("BackupCandidate() message = %q, want %q", got, test.want)
			}
		})
	}
}

func TestLockRefusesUnsafeBackupDirectory(t *testing.T) {
	t.Run("backup directory is a symbolic link", func(t *testing.T) {
		store := newTestStore(t, exampleFile(t))
		if err := os.MkdirAll(filepath.Dir(store.BackupDir()), 0o700); err != nil {
			t.Fatalf("create var directory: %v", err)
		}
		if err := os.Symlink(t.TempDir(), store.BackupDir()); err != nil {
			t.Fatalf("create link: %v", err)
		}
		_, err := store.Backup()
		if got := messageOf(err); got != "Sicherungsverzeichnis darf kein symbolischer Link sein" {
			t.Errorf("Backup() message = %q, want %q", got, "Sicherungsverzeichnis darf kein symbolischer Link sein")
		}
	})
	t.Run("lock file is a symbolic link", func(t *testing.T) {
		store := newTestStore(t, exampleFile(t))
		if err := os.MkdirAll(store.BackupDir(), 0o700); err != nil {
			t.Fatalf("create backup directory: %v", err)
		}
		target := filepath.Join(t.TempDir(), "target")
		writeFile(t, target, nil)
		if err := os.Symlink(target, filepath.Join(store.BackupDir(), ".lock")); err != nil {
			t.Fatalf("create link: %v", err)
		}
		if _, err := store.Backup(); err == nil {
			t.Errorf("Backup() = nil, want the linked lock file refused")
		}
		if got := readFileBytes(t, target); len(got) != 0 {
			t.Errorf("the link target was written to: %q", got)
		}
	})
	t.Run("var is a file", func(t *testing.T) {
		store := newTestStore(t, exampleFile(t))
		writeFile(t, filepath.Dir(store.BackupDir()), nil)
		if _, err := store.Backup(); err == nil {
			t.Errorf("Backup() = nil, want an error when var is a file")
		}
	})
	t.Run("configuration is missing", func(t *testing.T) {
		store := newTestStore(t, exampleFile(t))
		if err := os.Remove(store.Path()); err != nil {
			t.Fatalf("remove configuration: %v", err)
		}
		if _, err := store.Backup(); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Backup() error = %v, want fs.ErrNotExist", err)
		}
		if _, err := store.Apply(exampleConfig(t), ""); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Apply() error = %v, want fs.ErrNotExist", err)
		}
		if _, _, err := store.Current(); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Current() error = %v, want fs.ErrNotExist", err)
		}
		if _, err := store.BaseRevision(); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("BaseRevision() error = %v, want fs.ErrNotExist", err)
		}
	})
}

func TestApplyFailsCleanlyWhenStagingIsImpossible(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	original := exampleFile(t)
	store := newTestStore(t, original)
	if _, err := store.Backup(); err != nil { // creates the backup directory
		t.Fatalf("Backup() = %v", err)
	}
	dir := filepath.Dir(store.Path())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("make directory read-only: %v", err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	_, err := store.Apply(changed(t, 30), "")

	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Apply() in a read-only directory error = %v, want fs.ErrPermission", err)
	}
	if got := readFileBytes(t, store.Path()); string(got) != string(original) {
		t.Errorf("a failed change modified the active file")
	}
	if names, err := store.Backups(); err != nil || len(names) != 1 {
		t.Errorf("Backups() = %v, %v; want no backup for a change that could not be staged", names, err)
	}
}

func TestLockIsReleasedWhenAbandonedStagingFileCannotBeRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	original := exampleFile(t)
	store := newTestStore(t, original)
	if _, err := store.Backup(); err != nil { // creates the backup directory
		t.Fatalf("Backup() = %v", err)
	}
	dir := filepath.Dir(store.Path())
	orphan := filepath.Join(dir, ".hvv-config-abandoned.tmp")
	writeFile(t, orphan, []byte("partial"))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("make directory read-only: %v", err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	_, err := store.Apply(changed(t, 30), "")

	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Apply() with a staging file that cannot be removed error = %v, want fs.ErrPermission", err)
	}
	if got := readFileBytes(t, store.Path()); string(got) != string(original) {
		t.Errorf("a failed change modified the active file")
	}

	// The failed attempt does not keep the lock: the next one goes through
	// as soon as the directory is writable again.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("make directory writable: %v", err)
	}
	if _, err := store.Apply(changed(t, 30), ""); err != nil {
		t.Errorf("Apply() in the writable directory = %v, want nil", err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("abandoned staging file still exists (stat error = %v)", err)
	}
}

func TestApplySucceedsWhenDirectoryCannotBeSynced(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, path, exampleFile(t))
	var log bytes.Buffer
	store, err := NewStore(path, StoreOptions{Logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatalf("NewStore(%q) = %v", path, err)
	}
	// Files can be created and renamed in the directory, but it cannot be
	// opened, which syncing it requires.
	dir := filepath.Dir(store.Path())
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatalf("make directory unreadable: %v", err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	_, err = store.Apply(changed(t, 30), "")

	if err != nil {
		t.Fatalf("Apply() = %v, want nil: the rename is already in effect", err)
	}
	config, err := Load(store.Path())
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got := config.API.RefreshSeconds; got != 30 {
		t.Errorf("refresh_seconds after Apply() = %d, want 30", got)
	}
	if !strings.Contains(log.String(), "level=WARN") {
		t.Errorf("log = %q, want a warning about the directory that could not be synced", log.String())
	}
}

func TestStoreAdoptsOwnerOfConfiguration(t *testing.T) {
	// As root, new files must belong to the owner of the configuration so
	// that the service account can read them. The test runs as that owner,
	// which makes the ownership changes permitted no-ops.
	store := newTestStore(t, exampleFile(t))
	store.adoptOwner = true

	backup, err := store.Apply(changed(t, 30), "")

	if err != nil {
		t.Fatalf("Apply() with ownership adoption = %v, want nil", err)
	}
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("stat configuration: %v", err)
	}
	want := ownerOf(info)
	for _, path := range []string{store.BackupDir(), filepath.Join(store.BackupDir(), backup), filepath.Join(store.BackupDir(), ".lock")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := ownerOf(info); got != want {
			t.Errorf("owner of %s = %+v, want %+v", path, got, want)
		}
	}
}

// newTestStore returns a store whose configuration file holds content.
func newTestStore(t *testing.T, content []byte) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, path, content)
	store, err := NewStore(path, StoreOptions{ProducerVersion: "0.1.0-test"})
	if err != nil {
		t.Fatalf("NewStore(%q) = %v", path, err)
	}
	return store
}

// backupRecord is the envelope of a private backup.
type backupRecord struct {
	Format          string `json:"format"`
	SchemaVersion   int    `json:"schema_version"`
	ProducerVersion string `json:"producer_version"`
	PayloadBase64   string `json:"payload_base64"`
}

func readRecord(t *testing.T, store *Store, name string) backupRecord {
	t.Helper()
	var record backupRecord
	if err := json.Unmarshal(readFileBytes(t, filepath.Join(store.BackupDir(), name)), &record); err != nil {
		t.Fatalf("parse backup %s: %v", name, err)
	}
	return record
}
