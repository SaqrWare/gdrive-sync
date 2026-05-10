package cmd

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/SaqrWare/gdrive-sync/internal/auth"
	"github.com/spf13/cobra"
)

var revokeToken bool

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Remove cached OAuth token",
	RunE:  runLogout,
}

func init() {
	logoutCmd.Flags().BoolVar(&revokeToken, "revoke", false, "also revoke the token with Google")
	rootCmd.AddCommand(logoutCmd)
}

func runLogout(cmd *cobra.Command, args []string) error {
	configDir := filepath.Dir(cfgFile)
	tokenPath := auth.TokenPath(configDir)

	if revokeToken {
		token, err := auth.LoadToken(configDir)
		if err != nil {
			slog.Warn("could not load token for revocation", "error", err)
		} else {
			// Revoke via Google's endpoint
			revokeURL := "https://oauth2.googleapis.com/revoke?token=" + token.AccessToken
			slog.Info("revoking token with Google", "url", revokeURL)
			// Best-effort revocation via simple HTTP POST
			resp, err := http.Post(revokeURL, "application/x-www-form-urlencoded", nil)
			if err != nil {
				slog.Warn("token revocation request failed", "error", err)
			} else {
				resp.Body.Close()
				if resp.StatusCode == 200 {
					slog.Info("token revoked successfully")
				} else {
					slog.Warn("token revocation returned non-200", "status", resp.StatusCode)
				}
			}
		}
	}

	if err := os.Remove(tokenPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing token: %w", err)
	}

	fmt.Println("Logged out. Token removed.")
	return nil
}
