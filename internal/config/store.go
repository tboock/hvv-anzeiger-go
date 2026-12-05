package config

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// maxSnapshotBytes bounds a private backup file, which holds a
	// configuration of up to MaxBytes in base64.
	maxSnapshotBytes = 524_288
	// maxBackups is the number of private backups kept.
	maxBackups = 10
	// stagingPattern names the temporary files of a change. A file that
	// matches is the leftover of an interrupted writer.
	stagingPattern = ".hvv-config-*.tmp"
)

var backupName = regexp.MustCompile(`^backup-\d{8}T\d{12}Z-[a-f0-9]{12}\.json$`)

// StoreOptions configure a [Store].
type StoreOptions struct {
	// ProducerVersion is the release that writes the private backups. It is
	// recorded for diagnosis only and never decides whether a backup can be
	// restored.
	ProducerVersion string
	// Logger receives warnings about cleanup that could not be completed
	// after an otherwise successful operation. A nil Logger discards them.
	Logger *slog.Logger
}

// A Store changes the active configuration file safely.
//
// Every change is checked against the revision it was reviewed on, preceded
// by a private backup of the previous content and published by an atomic
// rename. A lock file serializes changes across processes, so a Store may be
// used concurrently, also together with the command line tools.
type Store struct {
	path        string
	backups     string
	version     string
	log         *slog.Logger
	lockTimeout time.Duration
	// adoptOwner makes new files and directories belong to the owner of the
	// configuration file. It is set when running as root, so that a service
	// running under another account can still read what root wrote.
	adoptOwner bool
}

// NewStore returns a store for the configuration file at path. The file does
// not have to exist yet.
//
// Backups are kept in the directory config-backups next to the file if that
// is inside a directory named var, otherwise in var/config-backups below the
// file's directory. Symbolic links in path are resolved first, so the
// configuration may be reached through an alias.
func NewStore(path string, opts StoreOptions) (*Store, error) {
	resolved, err := resolve(path)
	if err != nil {
		return nil, err
	}
	root := filepath.Dir(resolved)
	if filepath.Base(root) != "var" {
		root = filepath.Join(root, "var")
	}
	name := "config-backups"
	if base := filepath.Base(resolved); base != "config.json" {
		// Other configuration files keep separate histories.
		name += "-" + Revision([]byte(base))[:12]
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Store{
		path:        resolved,
		backups:     filepath.Join(root, name),
		version:     opts.ProducerVersion,
		log:         log,
		lockTimeout: 2 * time.Second,
		adoptOwner:  os.Geteuid() == 0,
	}, nil
}

// Path returns the resolved location of the configuration file.
func (s *Store) Path() string { return s.path }

// BackupDir returns the directory that holds the private backups.
func (s *Store) BackupDir() string { return s.backups }

// Current returns the active configuration and the revision of the file.
func (s *Store) Current() (*Config, string, error) {
	data, err := readFile(s.path, MaxBytes)
	if err != nil {
		return nil, "", err
	}
	config, err := parseActive(data)
	if err != nil {
		return nil, "", err
	}
	return config, Revision(data), nil
}

// BaseRevision returns the revision of the configuration file as it is now.
func (s *Store) BaseRevision() (string, error) {
	data, err := readFile(s.path, MaxBytes)
	if err != nil {
		return "", err
	}
	return Revision(data), nil
}

// A Preview describes what applying a candidate would change.
type Preview struct {
	// BaseRevision is the revision of the active file the preview was made
	// against; pass it to [Store.Apply].
	BaseRevision string `json:"base_revision"`
	// CandidateRevision identifies the candidate, so that a confirmation can
	// be tied to exactly the content that was shown.
	CandidateRevision string `json:"candidate_revision"`
	// CurrentInvalid reports that the active file could not be read as a
	// configuration. Changes then lists every setting of the candidate.
	CurrentInvalid bool     `json:"current_invalid"`
	Changes        []Change `json:"changes"`
}

// Preview compares candidate with the active configuration without writing
// anything.
func (s *Store) Preview(candidate *Config) (Preview, error) {
	normalized, err := normalize(candidate)
	if err != nil {
		return Preview{}, err
	}
	encoded, err := encodeFile(normalized.tree(), MaxBytes)
	if err != nil {
		return Preview{}, err
	}
	data, err := readFile(s.path, MaxBytes)
	if err != nil {
		return Preview{}, err
	}
	// A damaged active file must not block its own repair.
	before, err := parseActive(data)
	return Preview{
		BaseRevision:      Revision(data),
		CandidateRevision: Revision(encoded),
		CurrentInvalid:    err != nil,
		Changes:           Diff(before, normalized),
	}, nil
}

// Apply makes candidate the active configuration and returns the name of the
// backup that holds the previous content. If the file already has exactly the
// candidate's content, nothing is written and the name is empty.
//
// If expectedRevision is not empty and the file no longer has that revision,
// or another writer holds the lock for too long, Apply changes nothing and
// returns an error wrapping [ErrConflict].
func (s *Store) Apply(candidate *Config, expectedRevision string) (backup string, err error) {
	payload, err := Encode(candidate)
	if err != nil {
		return "", err
	}
	locked, err := s.lock()
	if err != nil {
		return "", err
	}
	defer locked.unlock()

	old, err := readFile(s.path, MaxBytes)
	if err != nil {
		return "", err
	}
	if expectedRevision != "" && Revision(old) != expectedRevision {
		return "", conflict("Konfiguration wurde inzwischen geändert; Vorschau erneut öffnen")
	}
	if bytes.Equal(old, payload) {
		return "", nil
	}
	// Stage the new content first: if the disk is full, the backup history
	// is not rotated for a change that cannot happen.
	staged, err := locked.stage(filepath.Dir(s.path), payload)
	if err != nil {
		return "", err
	}
	defer s.discard(staged)
	backup, err = locked.backup(old)
	if err != nil {
		return "", err
	}
	if err := os.Rename(staged, s.path); err != nil {
		return "", err
	}
	s.syncDir(filepath.Dir(s.path))
	return backup, nil
}

// Backup saves the current content of the configuration file as a private
// backup and returns its name.
func (s *Store) Backup() (string, error) {
	locked, err := s.lock()
	if err != nil {
		return "", err
	}
	defer locked.unlock()
	data, err := readFile(s.path, MaxBytes)
	if err != nil {
		return "", err
	}
	return locked.backup(data)
}

// Backups returns the names of the private backups, newest first.
func (s *Store) Backups() ([]string, error) {
	entries, err := os.ReadDir(s.backups)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && backupName.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

// BackupCandidate reads the private backup with the given name.
//
// Only backups in the envelope that [Store.Backup] and [Store.Apply] write
// are read. A backup of another schema version and a file without that
// envelope are rejected with an error wrapping [ErrUnsupportedSchema].
func (s *Store) BackupCandidate(name string) (*Config, error) {
	version, payload, err := s.snapshot(name)
	if err != nil {
		return nil, err
	}
	if version != CurrentSchemaVersion {
		return nil, unsupportedSchema(msgUnknownSchema)
	}
	return Parse(payload)
}

// snapshot returns the configuration bytes saved in a backup and the schema
// version they were saved under.
func (s *Store) snapshot(name string) (version int, payload []byte, err error) {
	if !backupName.MatchString(name) {
		return 0, nil, invalid("", "Ungültige Sicherungs-ID")
	}
	data, err := readFile(filepath.Join(s.backups, name), maxSnapshotBytes)
	if err != nil {
		return 0, nil, err
	}
	record, err := decode(data, maxSnapshotBytes)
	format, _ := record.lookup("format")
	if err != nil || format.kind != kindString || format.text != privateFormat {
		// Not a backup that a Store wrote, such as a copy of a
		// configuration file.
		return 0, nil, unsupportedSchema("Interne Sicherung hat kein unterstütztes Format")
	}
	encoded, _ := record.lookup("payload_base64")
	declared, _ := record.lookup("schema_version")
	// The standard decoder skips line breaks, which a backup never contains.
	if encoded.kind != kindString || declared.kind != kindInt || strings.ContainsAny(encoded.text, "\r\n") {
		return 0, nil, invalid("", msgCorruptSnapshot)
	}
	payload, err = base64.StdEncoding.DecodeString(encoded.text)
	if err != nil || len(payload) > MaxBytes {
		return 0, nil, invalid("", msgCorruptSnapshot)
	}
	return schemaNumber(declared), payload, nil
}

// lockedStore is a Store while the caller holds its lock. Operations that
// must not interleave with another writer are methods of this type.
type lockedStore struct {
	store *Store
	file  *os.File
	owner owner
}

// lock prepares the backup directory and takes the exclusive lock.
func (s *Store) lock() (*lockedStore, error) {
	if info, err := os.Lstat(s.backups); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return nil, invalid("", "Sicherungsverzeichnis darf kein symbolischer Link sein")
	}
	parent := filepath.Dir(s.backups)
	_, parentErr := os.Stat(parent)
	if err := os.MkdirAll(s.backups, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(s.backups, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Stat(s.path)
	if err != nil {
		return nil, err
	}
	locked := &lockedStore{store: s, owner: ownerOf(info)}
	if s.adoptOwner {
		if parentErr != nil {
			if err := os.Chown(parent, locked.owner.uid, locked.owner.gid); err != nil {
				return nil, err
			}
		}
		if err := os.Chown(s.backups, locked.owner.uid, locked.owner.gid); err != nil {
			return nil, err
		}
	}
	file, err := openLockFile(filepath.Join(s.backups, ".lock"))
	if err != nil {
		return nil, err
	}
	locked.file = file
	if err := locked.acquire(); err != nil {
		file.Close()
		return nil, err
	}
	// Recover only our own abandoned staging files after a crash.
	for _, dir := range []string{filepath.Dir(s.path), s.backups} {
		if err := removeStaging(dir); err != nil {
			locked.unlock()
			return nil, err
		}
	}
	return locked, nil
}

func (l *lockedStore) acquire() error {
	if l.store.adoptOwner {
		if err := l.file.Chown(l.owner.uid, l.owner.gid); err != nil {
			return err
		}
	}
	info, err := l.file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return invalid("", "Sperrdatei muss eine reguläre Datei sein")
	}
	if info.Size() == 0 {
		if _, err := l.file.Write([]byte("0")); err != nil {
			return err
		}
	}
	deadline := time.Now().Add(l.store.lockTimeout)
	for tryLock(l.file) != nil {
		if !time.Now().Before(deadline) {
			return conflict("Konfiguration wird gerade geändert; erneut versuchen")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

func (l *lockedStore) unlock() {
	if err := unlock(l.file); err != nil {
		l.store.log.Warn("Dateisperre wird durch Schließen der Datei freigegeben", "error", err)
	}
	l.file.Close()
}

func removeStaging(dir string) error {
	matches, err := filepath.Glob(filepath.Join(dir, stagingPattern))
	if err != nil {
		return err
	}
	for _, match := range matches {
		info, err := os.Lstat(match)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(match); err != nil {
			return err
		}
	}
	return nil
}

// stage writes payload to a private temporary file in dir and returns its
// path. The file is complete and durable, ready to be renamed into place.
func (l *lockedStore) stage(dir string, payload []byte) (path string, err error) {
	file, err := os.CreateTemp(dir, stagingPattern)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			file.Close()
			l.store.discard(file.Name())
		}
	}()
	if l.store.adoptOwner {
		if err := file.Chown(l.owner.uid, l.owner.gid); err != nil {
			return "", err
		}
	}
	if _, err := file.Write(payload); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return file.Name(), nil
}

// backup saves payload, the content of the configuration file, under a new
// name and drops the oldest backups beyond the limit.
func (l *lockedStore) backup(payload []byte) (string, error) {
	s := l.store
	names, err := s.Backups()
	if err != nil {
		return "", err
	}
	for i := maxBackups - 1; i < len(names); i++ {
		if err := os.Remove(filepath.Join(s.backups, names[i])); err != nil {
			return "", err
		}
	}
	var suffix [6]byte
	rand.Read(suffix[:]) // never fails; see crypto/rand
	now := time.Now().UTC()
	name := fmt.Sprintf("backup-%s%06dZ-%s.json",
		now.Format("20060102T150405"), now.Nanosecond()/1000, hex.EncodeToString(suffix[:]))
	record := objectNode(
		member{"format", stringNode(privateFormat)},
		member{"schema_version", intNode(CurrentSchemaVersion)},
		member{"producer_version", stringNode(s.version)},
		member{"payload_base64", stringNode(base64.StdEncoding.EncodeToString(payload))},
	)
	data, err := encodeFile(record, maxSnapshotBytes)
	if err != nil {
		return "", err
	}
	staged, err := l.stage(s.backups, data)
	if err != nil {
		return "", err
	}
	defer s.discard(staged)
	if err := os.Rename(staged, filepath.Join(s.backups, name)); err != nil {
		return "", err
	}
	s.syncDir(s.backups)
	return name, nil
}

// discard removes a staging file that is no longer needed. After a
// successful rename the file is already gone.
func (s *Store) discard(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("Temporäre Konfigurationsdatei konnte nicht bereinigt werden", "error", err)
	}
}

// syncDir makes a completed rename in dir durable. The change is already in
// effect, so a failure is logged rather than reported as a failed change.
func (s *Store) syncDir(dir string) {
	d, err := os.Open(dir)
	if err == nil {
		err = d.Sync()
		d.Close()
	}
	if err != nil {
		s.log.Warn("Verzeichnis-Synchronisierung ist nicht verfügbar", "error", err)
	}
}
