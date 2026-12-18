package history

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/filelock"
	_ "modernc.org/sqlite"
)

var (
	ErrUnavailable = errors.New("history search is unavailable")
	ErrSchema      = errors.New("history database schema is unsupported")
	ErrTooLarge    = errors.New("history database size limit reached")
)

const schemaV1 = `
CREATE TABLE history_meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
CREATE TABLE history_records (
    id TEXT PRIMARY KEY,
    source_type TEXT NOT NULL,
    source_record_id TEXT NOT NULL,
    source_ref TEXT NOT NULL,
    origin_source TEXT NOT NULL DEFAULT '',
    batch_id TEXT NOT NULL DEFAULT '',
    task_id TEXT NOT NULL DEFAULT '',
    phase TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    scope_id TEXT NOT NULL,
    project TEXT NOT NULL DEFAULT '',
    content_hash TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    epoch INTEGER NOT NULL DEFAULT 0,
    seq INTEGER NOT NULL DEFAULT 0,
    text TEXT NOT NULL,
    original_chars INTEGER NOT NULL,
    imported_anonymous INTEGER NOT NULL DEFAULT 0,
    indexed_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX history_records_source_unique
    ON history_records(source_type, source_record_id, batch_id);
CREATE INDEX history_records_scope_time
    ON history_records(scope_id, created_at DESC, id DESC);
CREATE INDEX history_records_project_time
    ON history_records(project, created_at DESC, id DESC);
CREATE INDEX history_records_source_ref
    ON history_records(source_type, source_ref, created_at, seq);
CREATE TABLE history_bigrams (
    term TEXT NOT NULL,
    record_id TEXT NOT NULL,
    PRIMARY KEY(term, record_id)
) WITHOUT ROWID;
CREATE TABLE history_unigrams (
    term TEXT NOT NULL,
    record_id TEXT NOT NULL,
    PRIMARY KEY(term, record_id)
) WITHOUT ROWID;
CREATE VIRTUAL TABLE history_fts USING fts5(
    record_id UNINDEXED,
    body,
    tokenize='trigram'
);
CREATE TABLE history_batches (
    batch_id TEXT PRIMARY KEY,
    source_ref TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    source_deadline INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    record_count INTEGER NOT NULL,
    source_missing INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE history_sources (
    source_type TEXT NOT NULL,
    source_ref TEXT NOT NULL,
    cursor_seq INTEGER NOT NULL DEFAULT 0,
    source_missing INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(source_type, source_ref)
);
`

// DB is an opened history database.
type DB struct {
	sql  *sql.DB
	cfg  *config.Config
	key  []byte
	path string
}

// Open opens the derived history database and applies the current schema under the cross-process
// history lock. It never changes conversation archives, M2 memory, or task logs.
func Open(cfg *config.Config) (*DB, error) {
	if cfg == nil {
		cfg = config.C()
	}
	dir := historyDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	_ = os.Chmod(dir, 0o700)
	if deletion.DBExists(cfg) {
		if _, err := os.Stat(keyPath(cfg)); os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: history scope key is missing; rebuild explicitly rather than rotating scopes", ErrUnavailable)
		}
	}
	key, err := ensureKey(cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	path := DBPath(cfg)
	release, err := filelock.Lock(lockPath(cfg), 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer release()

	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	sqlDB.SetMaxOpenConns(4)
	cleanup := func() {
		_ = sqlDB.Close()
	}
	for _, pragma := range []string{
		"PRAGMA busy_timeout = 2000",
		"PRAGMA foreign_keys = ON",
		"PRAGMA secure_delete = ON",
		"PRAGMA temp_store = MEMORY",
	} {
		if _, err := sqlDB.Exec(pragma); err != nil {
			cleanup()
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	var existingVersion int
	err = sqlDB.QueryRow(`SELECT value FROM history_meta WHERE key='schema_version'`).Scan(&existingVersion)
	if err != nil && !isNoSuchTable(err) && !errors.Is(err, sql.ErrNoRows) {
		cleanup()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if existingVersion > SchemaVersion {
		cleanup()
		return nil, fmt.Errorf("%w: database version %d is newer than supported version %d", ErrSchema, existingVersion, SchemaVersion)
	}
	if _, err := sqlDB.Exec("PRAGMA journal_mode = WAL"); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := migrate(sqlDB, cfg, path); err != nil {
		cleanup()
		return nil, err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, statErr := os.Stat(path + suffix); statErr == nil {
			_ = os.Chmod(path+suffix, 0o600)
		}
	}
	return &DB{sql: sqlDB, cfg: cfg, key: key, path: path}, nil
}

func openReadOnly(cfg *config.Config) (*sql.DB, error) {
	path := DBPath(cfg)
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String()+"?mode=ro")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 2000"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB, cfg *config.Config, path string) error {
	var version int
	err := db.QueryRow(`SELECT value FROM history_meta WHERE key='schema_version'`).Scan(&version)
	if err != nil && !isNoSuchTable(err) {
		if errors.Is(err, sql.ErrNoRows) {
			version = 0
		} else {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w: database version %d is newer than supported version %d", ErrSchema, version, SchemaVersion)
	}
	if version == SchemaVersion {
		return nil
	}
	if version > 0 {
		backup := path + ".bak-" + strconv.FormatInt(time.Now().Unix(), 10)
		if err := copyFile(path, backup, 0o600); err != nil {
			return fmt.Errorf("back up history database: %w", err)
		}
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, statErr := os.Stat(path + suffix); statErr == nil {
				_ = copyFile(path+suffix, backup+suffix, 0o600)
			}
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schemaV1); err != nil {
		return fmt.Errorf("%w: initialize schema: %v", ErrUnavailable, err)
	}
	if _, err := tx.Exec(`INSERT INTO history_meta(key, value) VALUES('schema_version', ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, strconv.Itoa(SchemaVersion)); err != nil {
		return fmt.Errorf("%w: record schema version: %v", ErrUnavailable, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit schema: %v", ErrUnavailable, err)
	}
	return nil
}

func isNoSuchTable(err error) bool {
	return err != nil && (containsFold(err.Error(), "no such table") || containsFold(err.Error(), "not a database"))
}

func containsFold(value, needle string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(needle))
}

func copyFile(src, dst string, perm os.FileMode) error {
	body, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, body, perm)
}

// Close releases the database handles.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// SchemaVersion reports the on-disk schema version.
func (d *DB) SchemaVersion() (int, error) {
	var value string
	if err := d.sql.QueryRow(`SELECT value FROM history_meta WHERE key='schema_version'`).Scan(&value); err != nil {
		return 0, err
	}
	return strconv.Atoi(value)
}

// Path returns the database path.
func (d *DB) Path() string { return d.path }

func (d *DB) enforceSizeLimit() error {
	if d.cfg.HistoryMaxDBBytes <= 0 {
		return nil
	}
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		st, err := os.Stat(d.path + suffix)
		if err == nil {
			total += st.Size()
		}
	}
	if total > d.cfg.HistoryMaxDBBytes {
		return ErrTooLarge
	}
	return nil
}

// Exists reports whether an M3 database is already installed.
func Exists(cfg *config.Config) bool { return deletion.DBExists(cfg) }

func sqliteError(err error) error {
	if err == nil {
		return nil
	}
	if containsFold(err.Error(), "malformed") ||
		containsFold(err.Error(), "not a database") ||
		containsFold(err.Error(), "database disk image") {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return err
}
