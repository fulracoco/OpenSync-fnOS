package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/config"
	"github.com/chenbin3625/OpenSync-fnOS/internal/membudget"

	_ "modernc.org/sqlite"
)

// Store manages split write (1 conn) and read (4 conns) SQLite WAL pools.
type Store struct {
	dbPath  string
	writeDB *sql.DB
	readDB  *sql.DB

	settingsMu     sync.RWMutex
	settingsCached bool
	settingsCache  config.AppSettings

	treeCountHints sync.Map // key: "base:<taskID>"|"local:<taskID>"|"remote:<taskID>" -> int
}

// Open initializes SQLite WAL pools at dbPath and runs pending schema migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	totalMem := membudget.SystemMemoryBytes()
	writeCacheKiB, readCacheKiB, readConns, tempStore := sqliteMemoryProfileFor(totalMem)
	mmapSize := sqliteMmapSizeFor(totalMem)
	writePragmas := []string{
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"busy_timeout(5000)",
		"foreign_keys(ON)",
		"journal_size_limit(67108864)",
		fmt.Sprintf("cache_size(%d)", writeCacheKiB),
		fmt.Sprintf("temp_store(%s)", tempStore),
	}
	if mmapSize > 0 {
		writePragmas = append(writePragmas, fmt.Sprintf("mmap_size(%d)", mmapSize))
	}
	writeParams := url.Values{"_pragma": writePragmas}
	writeDSN := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: writeParams.Encode(),
	}).String()
	writeDB, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open write db: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	if err := writeDB.PingContext(ctx); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("ping write db: %w", err)
	}

	readPragmas := []string{
		"query_only(ON)",
		"busy_timeout(5000)",
		fmt.Sprintf("cache_size(%d)", readCacheKiB),
		fmt.Sprintf("temp_store(%s)", tempStore),
	}
	if mmapSize > 0 {
		readPragmas = append(readPragmas, fmt.Sprintf("mmap_size(%d)", mmapSize))
	}
	readParams := url.Values{"_pragma": readPragmas}
	readDSN := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: readParams.Encode(),
	}).String()
	readDB, err := sql.Open("sqlite", readDSN)
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open read db: %w", err)
	}
	readDB.SetMaxOpenConns(readConns)
	readDB.SetMaxIdleConns(readConns)
	readDB.SetConnMaxIdleTime(5 * time.Minute)
	if err := readDB.PingContext(ctx); err != nil {
		_ = writeDB.Close()
		_ = readDB.Close()
		return nil, fmt.Errorf("ping read db: %w", err)
	}

	s := &Store{
		dbPath:  dbPath,
		writeDB: writeDB,
		readDB:  readDB,
	}
	if err := s.migrate(ctx); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	// Populate sqlite_stat1 on startup so long-running daemons get accurate query plans.
	_, _ = s.writeDB.ExecContext(ctx, "PRAGMA optimize=0x10002;")
	return s, nil
}

// sqliteMemoryProfile keeps SQLite page caches proportional to the device
// memory. The previous 16 MiB write + 4x8 MiB read configuration could pin
// roughly 48 MiB before any tree/diff allocations.
func sqliteMemoryProfile() (writeCacheKiB, readCacheKiB, readConns int, tempStore string) {
	return sqliteMemoryProfileFor(membudget.SystemMemoryBytes())
}

func sqliteMemoryProfileFor(total int64) (writeCacheKiB, readCacheKiB, readConns int, tempStore string) {
	switch {
	case total > 0 && total <= 2<<30:
		return -4000, -2000, 2, "FILE"
	case total <= 4<<30:
		return -8000, -4000, 4, "MEMORY"
	default:
		return -16000, -8000, 4, "MEMORY"
	}
}

func sqliteMmapSizeFor(total int64) int64 {
	switch {
	case total <= 2<<30:
		return 0
	case total <= 4<<30:
		return 64 << 20
	default:
		return 128 << 20
	}
}

// Close closes both read and write SQLite pools.
func (s *Store) Close() error {
	var firstErr error
	if s.readDB != nil {
		if err := s.readDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.writeDB != nil {
		_, _ = s.writeDB.Exec("PRAGMA optimize;")
		if err := s.writeDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// DataDir returns the directory that holds state.db and app-managed files.
func (s *Store) DataDir() string {
	if s == nil || s.dbPath == "" {
		return ""
	}
	return filepath.Dir(s.dbPath)
}

// DBStats summarizes database status for system diagnostics.
type DBStats struct {
	Path          string `json:"path"`
	JournalMode   string `json:"journal_mode"`
	SchemaVersion int    `json:"schema_version"`
	FileSizeBytes int64  `json:"file_size_bytes"`
	RemotesCount  int    `json:"remotes_count"`
	TasksCount    int    `json:"tasks_count"`
	OpenConflicts int    `json:"open_conflicts"`
}

// Stats returns live SQLite health metrics.
func (s *Store) Stats(ctx context.Context) (DBStats, error) {
	st := DBStats{Path: s.dbPath}
	if fi, err := os.Stat(s.dbPath); err == nil {
		st.FileSizeBytes = fi.Size()
	}
	if fi, err := os.Stat(s.dbPath + "-wal"); err == nil {
		st.FileSizeBytes += fi.Size()
	}
	if err := s.readDB.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&st.JournalMode); err != nil {
		return DBStats{}, fmt.Errorf("read journal mode: %w", err)
	}
	if err := s.readDB.QueryRowContext(ctx, `
		SELECT
			(SELECT COALESCE(MAX(version), 0) FROM schema_migrations),
			(SELECT COUNT(*) FROM remotes),
			(SELECT COUNT(*) FROM sync_tasks),
			(SELECT COUNT(*) FROM conflicts WHERE status = 'open');
	`).Scan(&st.SchemaVersion, &st.RemotesCount, &st.TasksCount, &st.OpenConflicts); err != nil {
		return DBStats{}, fmt.Errorf("read db stats: %w", err)
	}
	return st, nil
}
