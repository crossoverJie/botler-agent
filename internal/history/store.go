package history

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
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

const schemaV2 = `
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
    project TEXT NOT NULL DEFAULT '',
    content_hash TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    epoch INTEGER NOT NULL DEFAULT 0,
    seq INTEGER NOT NULL DEFAULT 0,
    text TEXT NOT NULL,
    original_chars INTEGER NOT NULL,
    indexed_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX history_records_source_unique
    ON history_records(source_type, source_record_id, batch_id);
CREATE INDEX history_records_time
    ON history_records(created_at DESC, id DESC);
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

// Open opens the global derived history database. It never migrates a scoped v1 database,
// validates legacy markers before touching files, and only creates schema v2 when no database
// exists yet.
func Open(cfg *config.Config) (*DB, error) {
	if cfg == nil {
		cfg = config.C()
	}
	dir := historyDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	_ = os.Chmod(dir, 0o700)
	path := DBPath(cfg)
	hadDatabase := false
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		hadDatabase = true
	}
	release, err := filelock.Lock(lockPath(cfg), 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer release()
	if err := rejectLegacyHistoryState(cfg); err != nil {
		return nil, err
	}
	manifest, err := readImportManifest(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		hadDatabase = true
	}
	if !hadDatabase && len(manifest.Sources) > 0 {
		return nil, fmt.Errorf("%w: import manifest exists without a history database; run history rebuild explicitly", ErrUnavailable)
	}
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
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
	version, err := readSchemaVersion(sqlDB)
	if err != nil {
		cleanup()
		return nil, err
	}
	if !hadDatabase && version == 0 {
		if err := initializeSchema(sqlDB); err != nil {
			cleanup()
			return nil, err
		}
		version = SchemaVersion
	} else if version != SchemaVersion {
		cleanup()
		return nil, fmt.Errorf("%w: database schema version is %d; expected %d (set aside the derived database and rebuild explicitly)",
			ErrSchema, version, SchemaVersion)
	}
	if _, err := sqlDB.Exec("PRAGMA journal_mode = WAL"); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	key, err := loadOrCreateCursorKey(sqlDB)
	if err != nil {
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

func rejectLegacyHistoryState(cfg *config.Config) error {
	if _, err := os.Stat(filepath.Join(historyDir(cfg), "history-scope.key")); err == nil {
		return fmt.Errorf("%w: legacy history-scope.key detected; scoped history is not migrated automatically", ErrSchema)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("%w: inspect legacy history-scope.key: %v", ErrUnavailable, err)
	}
	if _, err := readImportManifest(cfg); err != nil {
		return err
	}
	return nil
}

func readSchemaVersion(db *sql.DB) (int, error) {
	var raw string
	err := db.QueryRow(`SELECT value FROM history_meta WHERE key='schema_version'`).Scan(&raw)
	if err == nil {
		version, parseErr := strconv.Atoi(raw)
		if parseErr != nil {
			return 0, fmt.Errorf("%w: invalid stored schema version %q", ErrSchema, raw)
		}
		return version, nil
	}
	if isNoSuchTable(err) {
		return 0, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		if _, tableErr := db.Exec(`SELECT 1 FROM history_meta LIMIT 1`); tableErr != nil {
			return 0, fmt.Errorf("%w: %v", ErrSchema, tableErr)
		}
		return 0, nil
	}
	if containsFold(err.Error(), "malformed") ||
		containsFold(err.Error(), "not a database") ||
		containsFold(err.Error(), "database disk image") {
		return 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return 0, fmt.Errorf("%w: %v", ErrSchema, err)
}

func initializeSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schemaV2); err != nil {
		return fmt.Errorf("%w: initialize schema: %v", ErrUnavailable, err)
	}
	if _, err := tx.Exec(`INSERT INTO history_meta(key, value) VALUES('schema_version', ?)`,
		strconv.Itoa(SchemaVersion)); err != nil {
		return fmt.Errorf("%w: record schema version: %v", ErrUnavailable, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit schema: %v", ErrUnavailable, err)
	}
	return nil
}

func loadOrCreateCursorKey(db *sql.DB) ([]byte, error) {
	var encoded string
	err := db.QueryRow(`SELECT value FROM history_meta WHERE key='cursor_hmac_key'`).Scan(&encoded)
	if err == nil {
		key, decodeErr := base64.RawStdEncoding.DecodeString(strings.TrimSpace(encoded))
		if decodeErr != nil || len(key) != 32 {
			return nil, fmt.Errorf("%w: history cursor key is invalid", ErrUnavailable)
		}
		return key, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: read cursor key: %v", ErrUnavailable, err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("%w: generate cursor key: %v", ErrUnavailable, err)
	}
	if _, err := db.Exec(`INSERT INTO history_meta(key, value) VALUES('cursor_hmac_key', ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		base64.RawStdEncoding.EncodeToString(key)); err != nil {
		return nil, fmt.Errorf("%w: store cursor key: %v", ErrUnavailable, err)
	}
	return key, nil
}

func openReadOnly(cfg *config.Config) (*sql.DB, error) {
	if err := rejectLegacyHistoryState(cfg); err != nil {
		return nil, err
	}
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
	version, err := readSchemaVersion(db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if version != SchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%w: database schema version is %d; expected %d", ErrSchema, version, SchemaVersion)
	}
	return db, nil
}

func isNoSuchTable(err error) bool {
	return err != nil && containsFold(err.Error(), "no such table")
}

func containsFold(value, needle string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(needle))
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
