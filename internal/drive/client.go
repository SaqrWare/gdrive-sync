package drive

import (
	"context"
	"fmt"

	"github.com/SaqrWare/gdrive-sync/internal/auth"
	"golang.org/x/oauth2"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

// Client wraps the Google Drive API service.
type Client struct {
	Service *drive.Service
}

// NewClient creates a Drive client using a stored OAuth2 token.
func NewClient(cfg *oauth2.Config, configDir string) (*Client, error) {
	ts, err := auth.TokenSource(cfg, configDir)
	if err != nil {
		return nil, fmt.Errorf("getting token source: %w", err)
	}

	srv, err := drive.NewService(context.Background(), option.WithTokenSource(ts))
	if err != nil {
		return nil, fmt.Errorf("creating Drive service: %w", err)
	}

	return &Client{Service: srv}, nil
}

// NewClientFromToken creates a Drive client directly from a token source.
func NewClientFromToken(ts oauth2.TokenSource) (*Client, error) {
	srv, err := drive.NewService(context.Background(), option.WithTokenSource(ts))
	if err != nil {
		return nil, fmt.Errorf("creating Drive service: %w", err)
	}
	return &Client{Service: srv}, nil
}

// ResolveFolder finds a Drive folder by name or ID and returns (id, name).
// If the input looks like a Drive ID (no spaces, long alphanumeric), it tries
// to fetch it directly. Otherwise, it searches by name.
func (c *Client) ResolveFolder(nameOrID string) (string, string, error) {
	// Try as an ID first
	f, err := c.Service.Files.Get(nameOrID).
		Fields("id, name, mimeType").
		SupportsAllDrives(true).
		Do()
	if err == nil && f.MimeType == "application/vnd.google-apps.folder" {
		return f.Id, f.Name, nil
	}

	// Search by name
	query := fmt.Sprintf("name = '%s' and mimeType = 'application/vnd.google-apps.folder' and trashed = false", nameOrID)
	result, err := c.Service.Files.List().
		Q(query).
		Fields("files(id, name)").
		PageSize(10).
		SupportsAllDrives(true).
		IncludeItemsFromAllDrives(true).
		Do()
	if err != nil {
		return "", "", fmt.Errorf("searching for folder: %w", err)
	}

	if len(result.Files) == 0 {
		return "", "", fmt.Errorf("folder %q not found", nameOrID)
	}
	if len(result.Files) > 1 {
		fmt.Printf("Multiple folders named %q found:\n", nameOrID)
		for i, f := range result.Files {
			fmt.Printf("  %d. %s (ID: %s)\n", i+1, f.Name, f.Id)
		}
		fmt.Println("Using the first match. Specify the folder ID directly for precision.")
	}

	return result.Files[0].Id, result.Files[0].Name, nil
}
