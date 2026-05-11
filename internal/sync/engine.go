package sync

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/SaqrWare/gdrive-sync/internal/config"
	"github.com/SaqrWare/gdrive-sync/internal/drive"
)

// Engine orchestrates the bidirectional sync process.
type Engine struct {
	cfg       *config.Config
	client    *drive.Client
	state     *StateStore
	dryRun    bool
	force     bool
	direction string // "both", "up", "down"
	excludes  []string
}

// NewEngine creates a new sync engine.
func NewEngine(cfg *config.Config, client *drive.Client, state *StateStore, opts ...Option) *Engine {
	e := &Engine{
		cfg:       cfg,
		client:    client,
		state:     state,
		direction: "both",
	}
	for _, opt := range opts {
		opt(e)
	}
	// Merge config excludes with option excludes
	e.excludes = append(e.excludes, cfg.ExcludePatterns...)
	return e
}

// Option configures the sync engine.
type Option func(*Engine)

func WithDryRun(v bool) Option    { return func(e *Engine) { e.dryRun = v } }
func WithForce(v bool) Option     { return func(e *Engine) { e.force = v } }
func WithDirection(d string) Option { return func(e *Engine) { e.direction = d } }
func WithExcludes(patterns []string) Option {
	return func(e *Engine) { e.excludes = append(e.excludes, patterns...) }
}

// SyncResult summarizes the outcome of a sync run.
type SyncResult struct {
	Uploaded      int
	Downloaded    int
	DeletedLocal  int
	DeletedRemote int
	Conflicts     int
	Errors        []string
}

// Run performs one sync pass.
func (e *Engine) Run() (*SyncResult, error) {
	slog.Info("scanning local files", "path", e.cfg.LocalPath)
	localFiles, err := e.scanLocal()
	if err != nil {
		return nil, fmt.Errorf("scanning local: %w", err)
	}
	slog.Info("local scan complete", "files", len(localFiles))

	slog.Info("scanning remote files", "folder", e.cfg.RemoteFolderID)
	remoteFiles, err := e.scanRemote()
	if err != nil {
		return nil, fmt.Errorf("scanning remote: %w", err)
	}
	slog.Info("remote scan complete", "files", len(remoteFiles))

	stateRecords, err := e.state.All()
	if err != nil {
		return nil, fmt.Errorf("loading state: %w", err)
	}
	slog.Info("state loaded", "records", len(stateRecords))

	actions := ComputeActions(localFiles, remoteFiles, stateRecords)

	// Filter actions by direction
	actions = e.filterByDirection(actions)

	// Sort: folders first (creates), then files, then deletes last
	sort.Slice(actions, func(i, j int) bool {
		return actionPriority(actions[i]) < actionPriority(actions[j])
	})

	if len(actions) == 0 {
		slog.Info("everything is in sync")
		return &SyncResult{}, nil
	}

	// Set up graceful shutdown
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	return e.execute(ctx, actions, localFiles, remoteFiles)
}

// Status returns pending actions without executing them.
func (e *Engine) Status() ([]SyncAction, error) {
	localFiles, err := e.scanLocal()
	if err != nil {
		return nil, fmt.Errorf("scanning local: %w", err)
	}

	remoteFiles, err := e.scanRemote()
	if err != nil {
		return nil, fmt.Errorf("scanning remote: %w", err)
	}

	stateRecords, err := e.state.All()
	if err != nil {
		return nil, fmt.Errorf("loading state: %w", err)
	}

	return ComputeActions(localFiles, remoteFiles, stateRecords), nil
}

func (e *Engine) scanLocal() (map[string]*LocalFile, error) {
	files := make(map[string]*LocalFile)

	err := filepath.WalkDir(e.cfg.LocalPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(e.cfg.LocalPath, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		// Normalize to forward slashes
		rel = filepath.ToSlash(rel)

		if e.isExcluded(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if d.IsDir() {
			rel += "/"
			files[rel] = &LocalFile{
				RelativePath: rel,
				IsDir:        true,
			}
			return nil
		}

		info, err := d.Info()
		if err != nil {
			slog.Warn("skipping file", "path", rel, "error", err)
			return nil
		}

		lf := &LocalFile{
			RelativePath: rel,
			ModTime:      info.ModTime(),
			Size:         info.Size(),
		}

		// Compute MD5 lazily — check if state differs first
		if rec, _ := e.state.Get(rel); rec != nil {
			if info.Size() != rec.LocalSize || !info.ModTime().Truncate(time.Second).Equal(rec.LocalModTime.Truncate(time.Second)) {
				md5sum, err := fileMD5(path)
				if err != nil {
					slog.Warn("failed to compute MD5", "path", rel, "error", err)
				} else {
					lf.MD5 = md5sum
				}
			} else {
				lf.MD5 = rec.LocalMD5
			}
		} else {
			// New file — compute MD5
			md5sum, err := fileMD5(path)
			if err != nil {
				slog.Warn("failed to compute MD5", "path", rel, "error", err)
			} else {
				lf.MD5 = md5sum
			}
		}

		files[rel] = lf
		return nil
	})

	return files, err
}

func (e *Engine) scanRemote() (map[string]*RemoteFile, error) {
	records, err := e.client.ListFolderFiltered(e.cfg.RemoteFolderID, func(relPath string) bool {
		return e.isExcluded(strings.TrimSuffix(relPath, "/"))
	})
	if err != nil {
		return nil, err
	}

	files := make(map[string]*RemoteFile)
	for _, rec := range records {
		rel := rec.RelativePath
		if e.isExcluded(strings.TrimSuffix(rel, "/")) {
			continue
		}

		rf := &RemoteFile{
			RelativePath:   rel,
			ID:             rec.ID,
			ModTime:        rec.ModTime,
			Size:           rec.Size,
			MD5:            rec.MD5,
			MimeType:       rec.MimeType,
			IsGoogleDoc:    rec.IsGoogleDoc,
			GoogleMimeType: rec.GoogleMimeType,
			IsDir:          rec.IsFolder,
		}

		// For Google Docs, adjust the relative path to include the export extension
		if rec.IsGoogleDoc {
			localName := drive.LocalNameForGoogleDoc(rec.Name, rec.GoogleMimeType)
			// Replace the last component of the path
			dir := filepath.Dir(rel)
			if dir == "." {
				rf.RelativePath = localName
			} else {
				rf.RelativePath = dir + "/" + localName
			}
		}

		files[rf.RelativePath] = rf
	}

	return files, nil
}

func (e *Engine) filterByDirection(actions []SyncAction) []SyncAction {
	if e.direction == "both" {
		return actions
	}
	var filtered []SyncAction
	for _, a := range actions {
		switch e.direction {
		case "up":
			if a.Type == ActionUpload || a.Type == ActionDeleteRemote || a.Type == ActionRemoveState {
				filtered = append(filtered, a)
			}
		case "down":
			if a.Type == ActionDownload || a.Type == ActionDeleteLocal || a.Type == ActionRemoveState {
				filtered = append(filtered, a)
			}
		}
	}
	return filtered
}

func (e *Engine) execute(ctx context.Context, actions []SyncAction, localFiles map[string]*LocalFile, remoteFiles map[string]*RemoteFile) (*SyncResult, error) {
	result := &SyncResult{}

	// Build a map of remote folder paths → IDs for creating parent folders
	folderIDs := map[string]string{"": e.cfg.RemoteFolderID}
	for path, rf := range remoteFiles {
		if rf.IsDir {
			folderIDs[strings.TrimSuffix(path, "/")] = rf.ID
		}
	}

	for _, action := range actions {
		// Check for shutdown signal
		select {
		case <-ctx.Done():
			slog.Info("shutdown requested, stopping sync after current operation")
			return result, nil
		default:
		}

		if e.dryRun {
			fmt.Printf("[dry-run] %s: %s\n", action.Type, action.RelativePath)
			continue
		}

		slog.Info("executing", "action", action.Type.String(), "path", action.RelativePath)

		var err error
		switch action.Type {
		case ActionUpload:
			err = e.executeUpload(action, folderIDs)
			if err == nil {
				result.Uploaded++
			}
		case ActionDownload:
			err = e.executeDownload(action)
			if err == nil {
				result.Downloaded++
			}
		case ActionDeleteLocal:
			err = e.executeDeleteLocal(action)
			if err == nil {
				result.DeletedLocal++
			}
		case ActionDeleteRemote:
			err = e.executeDeleteRemote(action)
			if err == nil {
				result.DeletedRemote++
			}
		case ActionConflict:
			err = e.handleConflict(action, folderIDs)
			if err == nil {
				result.Conflicts++
			}
		case ActionRemoveState:
			err = e.state.Delete(action.RelativePath)
		}

		if err != nil {
			errMsg := fmt.Sprintf("%s %s: %v", action.Type, action.RelativePath, err)
			slog.Error("action failed", "error", errMsg)
			result.Errors = append(result.Errors, errMsg)
		}
	}

	return result, nil
}

func (e *Engine) executeUpload(action SyncAction, folderIDs map[string]string) error {
	l := action.Local
	if l == nil {
		return fmt.Errorf("no local file for upload")
	}

	if l.IsDir {
		// Create remote folder
		parentPath := filepath.Dir(strings.TrimSuffix(action.RelativePath, "/"))
		parentPath = filepath.ToSlash(parentPath)
		if parentPath == "." {
			parentPath = ""
		}
		parentID, ok := folderIDs[parentPath]
		if !ok {
			return fmt.Errorf("parent folder not found for %s", action.RelativePath)
		}
		name := strings.TrimSuffix(filepath.Base(action.RelativePath), "/")
		id, err := e.client.CreateFolder(parentID, name)
		if err != nil {
			return err
		}
		folderIDs[strings.TrimSuffix(action.RelativePath, "/")] = id
		return nil
	}

	localPath := filepath.Join(e.cfg.LocalPath, filepath.FromSlash(action.RelativePath))
	f, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("opening local file: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}

	parentPath := filepath.ToSlash(filepath.Dir(action.RelativePath))
	if parentPath == "." {
		parentPath = ""
	}
	parentID, ok := folderIDs[parentPath]
	if !ok {
		return fmt.Errorf("parent folder %q not found", parentPath)
	}

	var rec *drive.FileRecord
	if action.State != nil && action.State.RemoteID != "" {
		// Update existing file
		rec, err = e.client.Update(action.State.RemoteID, f, info.ModTime())
	} else {
		// Create new file
		rec, err = e.client.Upload(parentID, filepath.Base(action.RelativePath), f, info.ModTime())
	}
	if err != nil {
		return err
	}

	// Update state
	md5sum := l.MD5
	if md5sum == "" {
		md5sum, _ = fileMD5(localPath)
	}

	return e.state.Put(&StateRecord{
		RelativePath:  action.RelativePath,
		LocalModTime:  info.ModTime(),
		LocalSize:     info.Size(),
		LocalMD5:      md5sum,
		RemoteID:      rec.ID,
		RemoteModTime: rec.ModTime,
		RemoteMD5:     rec.MD5,
		RemoteSize:    rec.Size,
	})
}

func (e *Engine) executeDownload(action SyncAction) error {
	r := action.Remote
	if r == nil {
		return fmt.Errorf("no remote file for download")
	}

	localPath := filepath.Join(e.cfg.LocalPath, filepath.FromSlash(action.RelativePath))

	if r.IsDir {
		return os.MkdirAll(localPath, 0755)
	}

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
		return fmt.Errorf("creating parent dir: %w", err)
	}

	var body io.ReadCloser
	var err error

	if r.IsGoogleDoc {
		exportMime := drive.ExportMimeType(r.GoogleMimeType)
		if exportMime == "" {
			slog.Warn("unsupported Google Doc type, skipping", "type", r.GoogleMimeType, "path", action.RelativePath)
			return nil
		}
		body, err = e.client.Export(r.ID, exportMime)
	} else {
		body, err = e.client.Download(r.ID)
	}
	if err != nil {
		return err
	}
	defer body.Close()

	// Write to temp file then rename for atomicity
	tmpPath := localPath + ".gdrive-sync-tmp"
	tmp, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}

	if _, err := io.Copy(tmp, body); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("downloading content: %w", err)
	}
	tmp.Close()

	if err := os.Rename(tmpPath, localPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("renaming temp file: %w", err)
	}

	// Set modification time to match remote
	if err := os.Chtimes(localPath, r.ModTime, r.ModTime); err != nil {
		slog.Warn("failed to set mod time", "path", localPath, "error", err)
	}

	// Compute local MD5 of downloaded file
	md5sum, _ := fileMD5(localPath)

	info, _ := os.Stat(localPath)
	localSize := int64(0)
	localModTime := r.ModTime
	if info != nil {
		localSize = info.Size()
		localModTime = info.ModTime()
	}

	return e.state.Put(&StateRecord{
		RelativePath:   action.RelativePath,
		LocalModTime:   localModTime,
		LocalSize:      localSize,
		LocalMD5:       md5sum,
		RemoteID:       r.ID,
		RemoteModTime:  r.ModTime,
		RemoteMD5:      r.MD5,
		RemoteSize:     r.Size,
		IsGoogleDoc:    r.IsGoogleDoc,
		GoogleMimeType: r.GoogleMimeType,
		ExportMimeType: drive.ExportMimeType(r.GoogleMimeType),
	})
}

func (e *Engine) executeDeleteLocal(action SyncAction) error {
	localPath := filepath.Join(e.cfg.LocalPath, filepath.FromSlash(action.RelativePath))
	if err := os.Remove(localPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deleting local file: %w", err)
	}
	return e.state.Delete(action.RelativePath)
}

func (e *Engine) executeDeleteRemote(action SyncAction) error {
	if action.State == nil || action.State.RemoteID == "" {
		return fmt.Errorf("no remote ID for delete")
	}

	var err error
	if e.cfg.DeleteMode == "permanent" {
		err = e.client.Delete(action.State.RemoteID)
	} else {
		err = e.client.Trash(action.State.RemoteID)
	}
	if err != nil {
		return err
	}
	return e.state.Delete(action.RelativePath)
}

func (e *Engine) handleConflict(action SyncAction, folderIDs map[string]string) error {
	if e.force {
		// Local wins — upload local version
		slog.Info("conflict resolved: local wins (--force)", "path", action.RelativePath)
		return e.executeUpload(action, folderIDs)
	}

	// Interactive conflict resolution
	fmt.Printf("\nCONFLICT: %s\n", action.RelativePath)
	if action.Local != nil {
		fmt.Printf("  Local:  modified %s, size %d\n", action.Local.ModTime.Format(time.RFC3339), action.Local.Size)
	} else {
		fmt.Printf("  Local:  deleted\n")
	}
	if action.Remote != nil {
		fmt.Printf("  Remote: modified %s, size %d\n", action.Remote.ModTime.Format(time.RFC3339), action.Remote.Size)
	} else {
		fmt.Printf("  Remote: deleted\n")
	}
	fmt.Printf("  Choose: [l]ocal, [r]emote, [s]kip? ")

	reader := bufio.NewReader(os.Stdin)
	input, _ := reader.ReadString('\n')
	input = strings.TrimSpace(strings.ToLower(input))

	switch input {
	case "l":
		if action.Local != nil {
			return e.executeUpload(action, folderIDs)
		}
		return e.executeDeleteRemote(action)
	case "r":
		if action.Remote != nil {
			return e.executeDownload(action)
		}
		return e.executeDeleteLocal(action)
	default:
		slog.Info("conflict skipped", "path", action.RelativePath)
		return nil
	}
}

func (e *Engine) isExcluded(path string) bool {
	for _, pattern := range e.excludes {
		if matched, _ := filepath.Match(pattern, filepath.Base(path)); matched {
			return true
		}
		if matched, _ := filepath.Match(pattern, path); matched {
			return true
		}
	}
	return false
}

func actionPriority(a SyncAction) int {
	switch a.Type {
	case ActionDownload:
		if a.Remote != nil && a.Remote.IsDir {
			return 0 // Create folders first
		}
		return 2
	case ActionUpload:
		if a.Local != nil && a.Local.IsDir {
			return 1 // Create folders first
		}
		return 3
	case ActionDeleteLocal:
		return 4
	case ActionDeleteRemote:
		return 5
	case ActionConflict:
		return 6
	case ActionRemoveState:
		return 7
	default:
		return 8
	}
}

func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
