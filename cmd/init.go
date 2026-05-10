package cmd

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/SaqrWare/gdrive-sync/internal/auth"
	"github.com/SaqrWare/gdrive-sync/internal/config"
	"github.com/SaqrWare/gdrive-sync/internal/drive"
	"github.com/spf13/cobra"
)

var (
	initLocalPath  string
	initRemote     string
	initCredsFile  string
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize gdrive-sync: authenticate and configure",
	Long:  "Set up OAuth2 authentication with Google Drive, choose local and remote folders, and create the configuration file.",
	RunE:  runInit,
}

func init() {
	initCmd.Flags().StringVar(&initLocalPath, "local", "", "local folder path to sync")
	initCmd.Flags().StringVar(&initRemote, "remote", "", "Google Drive folder name or ID")
	initCmd.Flags().StringVar(&initCredsFile, "credentials", "", "path to Google OAuth2 credentials JSON file")
	initCmd.MarkFlagRequired("credentials")
	rootCmd.AddCommand(initCmd)
}

func runInit(cmd *cobra.Command, args []string) error {
	reader := bufio.NewReader(os.Stdin)
	configDir := filepath.Dir(cfgFile)

	// Get local path
	localPath := initLocalPath
	if localPath == "" {
		fmt.Print("Local folder path to sync: ")
		input, _ := reader.ReadString('\n')
		localPath = strings.TrimSpace(input)
	}

	absLocal, err := filepath.Abs(localPath)
	if err != nil {
		return fmt.Errorf("resolving local path: %w", err)
	}

	if err := os.MkdirAll(absLocal, 0755); err != nil {
		return fmt.Errorf("creating local folder: %w", err)
	}
	slog.Info("local folder ready", "path", absLocal)

	// Load OAuth credentials
	oauthCfg, err := auth.LoadCredentials(initCredsFile)
	if err != nil {
		return fmt.Errorf("loading credentials: %w", err)
	}

	// Authenticate
	fmt.Println("Starting Google OAuth2 authentication...")
	token, err := auth.Authenticate(oauthCfg, configDir)
	if err != nil {
		return fmt.Errorf("authentication failed: %w", err)
	}

	// Create Drive client
	client, err := drive.NewClient(oauthCfg, configDir)
	if err != nil {
		return fmt.Errorf("creating Drive client: %w", err)
	}
	_ = token

	// Resolve remote folder
	remoteName := initRemote
	if remoteName == "" {
		fmt.Print("Google Drive folder name or ID: ")
		input, _ := reader.ReadString('\n')
		remoteName = strings.TrimSpace(input)
	}

	folderID, folderName, err := client.ResolveFolder(remoteName)
	if err != nil {
		return fmt.Errorf("resolving Drive folder: %w", err)
	}
	slog.Info("remote folder resolved", "id", folderID, "name", folderName)

	// Copy credentials to config dir so sync/status can find them
	destCreds := filepath.Join(configDir, "credentials.json")
	if err := copyFile(initCredsFile, destCreds); err != nil {
		return fmt.Errorf("copying credentials: %w", err)
	}

	// Save config
	cfg := config.DefaultConfig()
	cfg.LocalPath = absLocal
	cfg.RemoteFolderID = folderID
	cfg.RemoteFolderName = folderName

	if err := cfg.Save(cfgFile); err != nil {
		return err
	}

	fmt.Printf("\nConfiguration saved to %s\n", cfgFile)
	fmt.Printf("  Local:  %s\n", absLocal)
	fmt.Printf("  Remote: %s (%s)\n", folderName, folderID)
	fmt.Println("\nRun 'gdrive-sync sync' to start syncing.")
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}
