package cmd

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/SaqrWare/gdrive-sync/internal/auth"
	"github.com/SaqrWare/gdrive-sync/internal/config"
	"github.com/SaqrWare/gdrive-sync/internal/drive"
	gsync "github.com/SaqrWare/gdrive-sync/internal/sync"
	"github.com/spf13/cobra"
)

var statusJSON bool

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show sync status",
	Long:  "Display pending changes and conflicts between local and remote.",
	RunE:  runStatus,
}

func init() {
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "output as JSON")
	rootCmd.AddCommand(statusCmd)
}

func runStatus(cmd *cobra.Command, args []string) error {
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

	engine := gsync.NewEngine(cfg, client, state)

	slog.Info("scanning for changes...")
	actions, err := engine.Status()
	if err != nil {
		return err
	}

	if len(actions) == 0 {
		if statusJSON {
			fmt.Println("[]")
		} else {
			fmt.Println("Everything is in sync.")
		}
		return nil
	}

	if statusJSON {
		type jsonAction struct {
			Action string `json:"action"`
			Path   string `json:"path"`
		}
		var items []jsonAction
		for _, a := range actions {
			items = append(items, jsonAction{
				Action: a.Type.String(),
				Path:   a.RelativePath,
			})
		}
		data, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(data))
		return nil
	}

	// Group by action type
	counts := make(map[string]int)
	for _, a := range actions {
		label := a.Type.String()
		counts[label]++
		fmt.Printf("  %-15s %s\n", label, a.RelativePath)
	}

	fmt.Printf("\nSummary: ")
	first := true
	for label, count := range counts {
		if !first {
			fmt.Print(", ")
		}
		fmt.Printf("%d %s", count, label)
		first = false
	}
	fmt.Println()

	return nil
}
