package sync

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const createTableSQL = `
CREATE TABLE IF NOT EXISTS sync_state (
	relative_path TEXT PRIMARY KEY,
	local_mod_time TEXT,
	local_size INTEGER,
	local_md5 TEXT,
	remote_id TEXT,
	remote_mod_time TEXT,
	remote_md5 TEXT,
	remote_size INTEGER,
	is_google_doc INTEGER DEFAULT 0,
	google_mime_type TEXT,
	export_mime_type TEXT,
	last_synced_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_remote_id ON sync_state(remote_id);
`

// StateRecord represents a file's sync state from the database.
type StateRecord struct {
	RelativePath   string
	LocalModTime   time.Time
	LocalSize      int64
	LocalMD5       string
	RemoteID       string
	RemoteModTime  time.Time
	RemoteMD5      string
	RemoteSize     int64
	IsGoogleDoc    bool
	GoogleMimeType string
	ExportMimeType string
	LastSyncedAt   time.Time
}

// StateStore manages the sync state SQLite database.
type StateStore struct {
	db *sql.DB
}

// NewStateStore opens or creates the sync state database.
func NewStateStore(configDir string) (*StateStore, error) {
	dbPath := filepath.Join(configDir, "state.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		return nil, fmt.Errorf("creating state dir: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("opening state db: %w", err)
	}

	if _, err := db.Exec(createTableSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating state table: %w", err)
	}

	return &StateStore{db: db}, nil
}

// Get retrieves a state record by relative path.
func (s *StateStore) Get(relativePath string) (*StateRecord, error) {
	row := s.db.QueryRow(`SELECT relative_path, local_mod_time, local_size, local_md5,
		remote_id, remote_mod_time, remote_md5, remote_size,
		is_google_doc, google_mime_type, export_mime_type, last_synced_at
		FROM sync_state WHERE relative_path = ?`, relativePath)
	return scanRecord(row)
}

// Put inserts or updates a state record.
func (s *StateStore) Put(rec *StateRecord) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO sync_state
		(relative_path, local_mod_time, local_size, local_md5,
		 remote_id, remote_mod_time, remote_md5, remote_size,
		 is_google_doc, google_mime_type, export_mime_type, last_synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.RelativePath,
		rec.LocalModTime.UTC().Format(time.RFC3339),
		rec.LocalSize,
		rec.LocalMD5,
		rec.RemoteID,
		rec.RemoteModTime.UTC().Format(time.RFC3339),
		rec.RemoteMD5,
		rec.RemoteSize,
		boolToInt(rec.IsGoogleDoc),
		rec.GoogleMimeType,
		rec.ExportMimeType,
		time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("saving state for %s: %w", rec.RelativePath, err)
	}
	return nil
}

// Delete removes a state record.
func (s *StateStore) Delete(relativePath string) error {
	_, err := s.db.Exec("DELETE FROM sync_state WHERE relative_path = ?", relativePath)
	if err != nil {
		return fmt.Errorf("deleting state for %s: %w", relativePath, err)
	}
	return nil
}

// All returns all state records.
func (s *StateStore) All() (map[string]*StateRecord, error) {
	rows, err := s.db.Query(`SELECT relative_path, local_mod_time, local_size, local_md5,
		remote_id, remote_mod_time, remote_md5, remote_size,
		is_google_doc, google_mime_type, export_mime_type, last_synced_at
		FROM sync_state`)
	if err != nil {
		return nil, fmt.Errorf("querying all state: %w", err)
	}
	defer rows.Close()

	records := make(map[string]*StateRecord)
	for rows.Next() {
		rec, err := scanRows(rows)
		if err != nil {
			return nil, err
		}
		records[rec.RelativePath] = rec
	}
	return records, rows.Err()
}

// Close closes the database connection.
func (s *StateStore) Close() error {
	return s.db.Close()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRecord(row *sql.Row) (*StateRecord, error) {
	rec := &StateRecord{}
	var localMod, remoteMod, lastSync string
	var isDoc int

	err := row.Scan(
		&rec.RelativePath, &localMod, &rec.LocalSize, &rec.LocalMD5,
		&rec.RemoteID, &remoteMod, &rec.RemoteMD5, &rec.RemoteSize,
		&isDoc, &rec.GoogleMimeType, &rec.ExportMimeType, &lastSync,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scanning state record: %w", err)
	}

	rec.LocalModTime, _ = time.Parse(time.RFC3339, localMod)
	rec.RemoteModTime, _ = time.Parse(time.RFC3339, remoteMod)
	rec.LastSyncedAt, _ = time.Parse(time.RFC3339, lastSync)
	rec.IsGoogleDoc = isDoc != 0
	return rec, nil
}

func scanRows(rows *sql.Rows) (*StateRecord, error) {
	rec := &StateRecord{}
	var localMod, remoteMod, lastSync string
	var isDoc int

	err := rows.Scan(
		&rec.RelativePath, &localMod, &rec.LocalSize, &rec.LocalMD5,
		&rec.RemoteID, &remoteMod, &rec.RemoteMD5, &rec.RemoteSize,
		&isDoc, &rec.GoogleMimeType, &rec.ExportMimeType, &lastSync,
	)
	if err != nil {
		return nil, fmt.Errorf("scanning state row: %w", err)
	}

	rec.LocalModTime, _ = time.Parse(time.RFC3339, localMod)
	rec.RemoteModTime, _ = time.Parse(time.RFC3339, remoteMod)
	rec.LastSyncedAt, _ = time.Parse(time.RFC3339, lastSync)
	rec.IsGoogleDoc = isDoc != 0
	return rec, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
