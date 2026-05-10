package sync

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// WatchConfig holds configuration for watch mode.
type WatchConfig struct {
	// PollInterval is how often to poll Google Drive for remote changes.
	PollInterval time.Duration
	// Debounce is the delay after a local filesystem event before triggering sync.
	Debounce time.Duration
}

// DefaultWatchConfig returns sensible defaults.
func DefaultWatchConfig() WatchConfig {
	return WatchConfig{
		PollInterval: 30 * time.Second,
		Debounce:     2 * time.Second,
	}
}

// Watch runs the sync engine in watch mode: it monitors local filesystem
// changes via fsnotify, polls Drive on an interval, and triggers sync runs
// when changes are detected.
func (e *Engine) Watch(wcfg WatchConfig) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("creating filesystem watcher: %w", err)
	}
	defer watcher.Close()

	// Add the local path and all subdirectories
	if err := watchRecursive(watcher, e.cfg.LocalPath); err != nil {
		return fmt.Errorf("watching local path: %w", err)
	}
	slog.Info("watching for local changes", "path", e.cfg.LocalPath)

	// Run initial sync
	fmt.Println("Running initial sync...")
	if err := e.runSyncPass(); err != nil {
		slog.Error("initial sync failed", "error", err)
	}

	fmt.Printf("Watch mode active. Polling Drive every %s. Press Ctrl+C to stop.\n", wcfg.PollInterval)

	// Debounce channel: local changes trigger a sync after the debounce period
	var syncing atomic.Bool
	triggerSync := make(chan struct{}, 1)

	// Local filesystem event handler with debounce
	go func() {
		var debounceTimer *time.Timer

		for {
			select {
			case <-ctx.Done():
				if debounceTimer != nil {
					debounceTimer.Stop()
				}
				return

			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				slog.Debug("fs event", "op", event.Op, "path", event.Name)

				// If a new directory was created, watch it too
				if event.Has(fsnotify.Create) {
					if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
						watchRecursive(watcher, event.Name)
					}
				}

				// Debounce: reset the timer on each event
				if debounceTimer != nil {
					debounceTimer.Stop()
				}
				debounceTimer = time.AfterFunc(wcfg.Debounce, func() {
					select {
					case triggerSync <- struct{}{}:
					default: // sync already queued
					}
				})

			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				slog.Warn("watcher error", "error", err)
			}
		}
	}()

	// Drive polling ticker
	pollTicker := time.NewTicker(wcfg.PollInterval)
	defer pollTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			fmt.Println("\nShutting down watch mode...")
			return nil

		case <-triggerSync:
			if syncing.CompareAndSwap(false, true) {
				slog.Info("local changes detected, syncing...")
				if err := e.runSyncPass(); err != nil {
					slog.Error("sync failed", "error", err)
				}
				syncing.Store(false)
			}

		case <-pollTicker.C:
			if syncing.CompareAndSwap(false, true) {
				slog.Debug("polling Drive for remote changes...")
				if err := e.runSyncPass(); err != nil {
					slog.Error("poll sync failed", "error", err)
				}
				syncing.Store(false)
			}
		}
	}
}

// runSyncPass runs a single sync and prints the result.
func (e *Engine) runSyncPass() error {
	result, err := e.Run()
	if err != nil {
		return err
	}

	total := result.Uploaded + result.Downloaded + result.DeletedLocal + result.DeletedRemote
	if total > 0 {
		fmt.Printf("[%s] Synced: %d up, %d down, %d del-local, %d del-remote",
			time.Now().Format("15:04:05"),
			result.Uploaded, result.Downloaded, result.DeletedLocal, result.DeletedRemote)
		if result.Conflicts > 0 {
			fmt.Printf(", %d conflicts", result.Conflicts)
		}
		fmt.Println()
	}

	if len(result.Errors) > 0 {
		for _, e := range result.Errors {
			slog.Error("sync error", "detail", e)
		}
	}

	return nil
}

// watchRecursive adds a directory and all subdirectories to the watcher.
func watchRecursive(w *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip inaccessible dirs
		}
		if d.IsDir() {
			// Skip hidden directories
			if name := d.Name(); name != "." && len(name) > 0 && name[0] == '.' {
				return filepath.SkipDir
			}
			if err := w.Add(path); err != nil {
				slog.Debug("failed to watch dir", "path", path, "error", err)
			}
		}
		return nil
	})
}
