package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
)

const (
	redirectPort = 8089
	tokenFile    = "token.json"
)

func oauthConfig(port int) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     "", // User must provide via credentials.json or init
		ClientSecret: "",
		Scopes:       []string{drive.DriveScope},
		Endpoint:     google.Endpoint,
		RedirectURL:  fmt.Sprintf("http://localhost:%d/callback", port),
	}
}

// LoadCredentials reads a Google OAuth2 credentials JSON file (Desktop app type)
// and returns the oauth2.Config.
func LoadCredentials(credPath string) (*oauth2.Config, error) {
	data, err := os.ReadFile(credPath)
	if err != nil {
		return nil, fmt.Errorf("reading credentials file: %w", err)
	}
	cfg, err := google.ConfigFromJSON(data, drive.DriveScope)
	if err != nil {
		return nil, fmt.Errorf("parsing credentials: %w", err)
	}
	cfg.RedirectURL = fmt.Sprintf("http://localhost:%d/callback", redirectPort)
	return cfg, nil
}

// Authenticate performs the full OAuth2 flow: opens a browser, waits for the
// callback, exchanges the code for a token, and saves it to disk.
func Authenticate(cfg *oauth2.Config, configDir string) (*oauth2.Token, error) {
	state, err := randomState()
	if err != nil {
		return nil, err
	}

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", redirectPort))
	if err != nil {
		return nil, fmt.Errorf("starting callback server: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != state {
			errCh <- fmt.Errorf("invalid state parameter")
			http.Error(w, "Invalid state", http.StatusBadRequest)
			return
		}
		if errMsg := r.URL.Query().Get("error"); errMsg != "" {
			errCh <- fmt.Errorf("auth error: %s", errMsg)
			fmt.Fprintf(w, "Authentication failed: %s. You can close this tab.", errMsg)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			errCh <- fmt.Errorf("no code in callback")
			http.Error(w, "No code received", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, "<html><body><h2>Authentication successful!</h2><p>You can close this tab and return to the terminal.</p></body></html>")
		codeCh <- code
	})

	srv := &http.Server{Handler: mux}
	go func() {
		if serveErr := srv.Serve(listener); serveErr != http.ErrServerClosed {
			errCh <- serveErr
		}
	}()

	authURL := cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	fmt.Printf("\nOpening browser for Google authentication...\n")
	fmt.Printf("If the browser doesn't open, visit this URL:\n%s\n\n", authURL)
	openBrowser(authURL)

	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		srv.Close()
		return nil, err
	case <-time.After(5 * time.Minute):
		srv.Close()
		return nil, fmt.Errorf("authentication timed out after 5 minutes")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv.Shutdown(ctx)

	token, err := cfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchanging code for token: %w", err)
	}

	if err := SaveToken(configDir, token); err != nil {
		return nil, err
	}

	slog.Info("authentication successful")
	return token, nil
}

// TokenPath returns the path to the stored token file.
func TokenPath(configDir string) string {
	return filepath.Join(configDir, tokenFile)
}

// LoadToken reads a stored OAuth2 token from disk.
func LoadToken(configDir string) (*oauth2.Token, error) {
	path := TokenPath(configDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading token: %w", err)
	}
	var token oauth2.Token
	if err := json.Unmarshal(data, &token); err != nil {
		return nil, fmt.Errorf("parsing token: %w", err)
	}
	return &token, nil
}

// SaveToken writes an OAuth2 token to disk with restricted permissions.
func SaveToken(configDir string, token *oauth2.Token) error {
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}
	data, err := json.MarshalIndent(token, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling token: %w", err)
	}
	path := TokenPath(configDir)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("writing token: %w", err)
	}
	slog.Debug("token saved", "path", path)
	return nil
}

// TokenSource returns a token source that automatically refreshes and persists
// the token when it expires.
func TokenSource(cfg *oauth2.Config, configDir string) (oauth2.TokenSource, error) {
	token, err := LoadToken(configDir)
	if err != nil {
		return nil, err
	}
	return &persistingTokenSource{
		base:      cfg.TokenSource(context.Background(), token),
		configDir: configDir,
	}, nil
}

type persistingTokenSource struct {
	base      oauth2.TokenSource
	configDir string
	last      *oauth2.Token
}

func (p *persistingTokenSource) Token() (*oauth2.Token, error) {
	token, err := p.base.Token()
	if err != nil {
		return nil, err
	}
	// If the token changed (was refreshed), persist it
	if p.last == nil || token.AccessToken != p.last.AccessToken {
		if saveErr := SaveToken(p.configDir, token); saveErr != nil {
			slog.Warn("failed to persist refreshed token", "error", saveErr)
		}
		p.last = token
	}
	return token, nil
}

func randomState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating random state: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		return
	}
	cmd.Start()
}
