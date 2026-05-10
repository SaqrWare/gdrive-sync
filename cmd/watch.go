package cmd

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/SaqrWare/gdrive-sync/internal/auth"
	"github.com/SaqrWare/gdrive-sync/internal/config"
	"github.com/SaqrWare/gdrive-sync/internal/drive"
	gsync "github.com/SaqrWare/gdrive-sync/internal/sync"
	"github.com/spf13/cobra"
)

var (
	watchPollInterval time.Duration
	watchDebounce     time.Duration
	watchDirection    string
	watchForce        bool
	watchExclude      []string
)

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Watch for changes and sync automatically",
	Long:  "Monitor the local folder for changes and poll Google Drive periodically, syncing automatically when changes are detected.",
	RunE:  runWatch,
}

func init() {
	watchCmd.Flags().DurationVar(&watchPollInterval, "poll", 30*time.Second, "how often to poll Google Drive for remote changes")
	watchCmd.Flags().DurationVar(&watchDebounce, "debounce", 2*time.Second, "delay after local change before triggering sync")
	watchCmd.Flags().StringVar(&watchDirection, "direction", "both", "sync direction: both, up, down")
	watchCmd.Flags().BoolVar(&watchForce, "force", false, "resolve conflicts with local-wins strategy")
	watchCmd.Flags().StringSliceVar(&watchExclude, "exclude", nil, "glob patterns to exclude")
	rootCmd.AddCommand(watchCmd)
}

func runWatch(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return fmt.Errorf("loading config: %w\nRun 'gdrive-sync init' first.", err)
	}

	configDir := filepath.Dir(cfgFile)
	oauthCfg, err := auth.LoadCredentials(filepath.Join(configDir, "credentials.json"))
	if err != nil {
		return fmt.Errorf("loading credentials: %w", err)
	}

	client, err := drive.NewClient(oauthCfg, configDir)
	if err != nil {
		return fmt.Errorf("creating Drive client: %w", err)
	}

	state, err := gsync.NewStateStore(configDir)
	if err != nil {
		return fmt.Errorf("opening state database: %w", err)
	}
	defer state.Close()

	engine := gsync.NewEngine(cfg, client, state,
		gsync.WithDryRun(dryRun),
		gsync.WithForce(watchForce),
		gsync.WithDirection(watchDirection),
		gsync.WithExcludes(watchExclude),
	)

	return engine.Watch(gsync.WatchConfig{
		PollInterval: watchPollInterval,
		Debounce:     watchDebounce,
	})
}
