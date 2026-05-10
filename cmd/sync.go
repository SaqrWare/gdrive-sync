package cmd

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/SaqrWare/gdrive-sync/internal/auth"
	"github.com/SaqrWare/gdrive-sync/internal/config"
	"github.com/SaqrWare/gdrive-sync/internal/drive"
	gsync "github.com/SaqrWare/gdrive-sync/internal/sync"
	"github.com/spf13/cobra"
)

var (
	syncDirection string
	syncForce     bool
	syncExclude   []string
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Run bidirectional sync",
	Long:  "Synchronize files between the local folder and Google Drive.",
	RunE:  runSync,
}

func init() {
	syncCmd.Flags().StringVar(&syncDirection, "direction", "both", "sync direction: both, up, down")
	syncCmd.Flags().BoolVar(&syncForce, "force", false, "resolve conflicts with local-wins strategy")
	syncCmd.Flags().StringSliceVar(&syncExclude, "exclude", nil, "glob patterns to exclude")
	rootCmd.AddCommand(syncCmd)
}

func runSync(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return fmt.Errorf("loading config: %w\nRun 'gdrive-sync init' first.", err)
	}

	configDir := filepath.Dir(cfgFile)
	oauthCfg, err := auth.LoadCredentials(filepath.Join(configDir, "credentials.json"))
	if err != nil {
		// Try loading credentials from the config directory
		return fmt.Errorf("loading credentials: %w\nRun 'gdrive-sync init --credentials <path>' first.", err)
	}

	client, err := drive.NewClient(oauthCfg, configDir)
	if err != nil {
		return fmt.Errorf("creating Drive client: %w\nTry 'gdrive-sync init' to re-authenticate.", err)
	}

	state, err := gsync.NewStateStore(configDir)
	if err != nil {
		return fmt.Errorf("opening state database: %w", err)
	}
	defer state.Close()

	engine := gsync.NewEngine(cfg, client, state,
		gsync.WithDryRun(dryRun),
		gsync.WithForce(syncForce),
		gsync.WithDirection(syncDirection),
		gsync.WithExcludes(syncExclude),
	)

	result, err := engine.Run()
	if err != nil {
		return err
	}

	fmt.Println()
	fmt.Printf("Sync complete: %d uploaded, %d downloaded, %d deleted local, %d deleted remote",
		result.Uploaded, result.Downloaded, result.DeletedLocal, result.DeletedRemote)
	if result.Conflicts > 0 {
		fmt.Printf(", %d conflicts", result.Conflicts)
	}
	fmt.Println()

	if len(result.Errors) > 0 {
		fmt.Printf("\n%d errors occurred:\n", len(result.Errors))
		for _, e := range result.Errors {
			fmt.Printf("  - %s\n", e)
		}
		slog.Warn("sync completed with errors", "count", len(result.Errors))
	}

	return nil
}
