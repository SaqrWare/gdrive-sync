package drive

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
)

// FileRecord holds metadata for a file from Google Drive.
type FileRecord struct {
	ID             string
	Name           string
	RelativePath   string
	MimeType       string
	ModTime        time.Time
	Size           int64
	MD5            string
	IsGoogleDoc    bool
	GoogleMimeType string
	IsFolder       bool
}

const fileFields = "id, name, mimeType, modifiedTime, md5Checksum, size, parents"
const listFields = "nextPageToken, files(" + fileFields + ")"

// ListFolder recursively lists all files in a Drive folder.
func (c *Client) ListFolder(folderID string) ([]FileRecord, error) {
	return c.ListFolderFiltered(folderID, nil)
}

// ListFolderFiltered recursively lists files, but skips folders (and their
// entire subtree) for which skipDir returns true. The path passed to skipDir
// is the folder's relative path with trailing slash, matching the convention
// used elsewhere (e.g. "node_modules/", "build/"). A nil skipDir is equivalent
// to ListFolder.
func (c *Client) ListFolderFiltered(folderID string, skipDir func(relPath string) bool) ([]FileRecord, error) {
	var records []FileRecord
	err := c.listRecursive(folderID, "", &records, skipDir)
	return records, err
}

func (c *Client) listRecursive(folderID, prefix string, records *[]FileRecord, skipDir func(string) bool) error {
	pageToken := ""
	for {
		query := fmt.Sprintf("'%s' in parents and trashed = false", folderID)
		call := c.Service.Files.List().
			Q(query).
			Fields(listFields).
			PageSize(1000).
			SupportsAllDrives(true).
			IncludeItemsFromAllDrives(true)

		if pageToken != "" {
			call = call.PageToken(pageToken)
		}

		result, err := call.Do()
		if err != nil {
			return fmt.Errorf("listing folder %s: %w", folderID, err)
		}

		for _, f := range result.Files {
			isGoogleDoc := strings.HasPrefix(f.MimeType, "application/vnd.google-apps.")
			isFolder := f.MimeType == "application/vnd.google-apps.folder"

			modTime, _ := time.Parse(time.RFC3339, f.ModifiedTime)

			relPath := prefix + f.Name
			if isFolder {
				relPath += "/"
			}

			if isFolder && skipDir != nil && skipDir(relPath) {
				slog.Debug("skipping excluded remote folder", "path", relPath)
				continue
			}

			rec := FileRecord{
				ID:             f.Id,
				Name:           f.Name,
				RelativePath:   relPath,
				MimeType:       f.MimeType,
				ModTime:        modTime,
				Size:           f.Size,
				MD5:            f.Md5Checksum,
				IsGoogleDoc:    isGoogleDoc && !isFolder,
				GoogleMimeType: f.MimeType,
				IsFolder:       isFolder,
			}
			*records = append(*records, rec)

			if isFolder {
				if err := c.listRecursive(f.Id, relPath, records, skipDir); err != nil {
					return err
				}
			}
		}

		pageToken = result.NextPageToken
		if pageToken == "" {
			break
		}
	}
	return nil
}

// Download retrieves the content of a binary (non-Google Docs) file.
func (c *Client) Download(fileID string) (io.ReadCloser, error) {
	resp, err := c.Service.Files.Get(fileID).
		SupportsAllDrives(true).
		Download()
	if err != nil {
		return nil, fmt.Errorf("downloading file %s: %w", fileID, err)
	}
	return resp.Body, nil
}

// Upload creates a new file in the specified parent folder.
func (c *Client) Upload(parentID, name string, r io.Reader, modTime time.Time) (*FileRecord, error) {
	meta := &drive.File{
		Name:         name,
		Parents:      []string{parentID},
		ModifiedTime: modTime.UTC().Format(time.RFC3339),
	}

	f, err := c.Service.Files.Create(meta).
		Media(r).
		Fields(fileFields).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("uploading %s: %w", name, err)
	}

	mt, _ := time.Parse(time.RFC3339, f.ModifiedTime)
	return &FileRecord{
		ID:       f.Id,
		Name:     f.Name,
		MimeType: f.MimeType,
		ModTime:  mt,
		Size:     f.Size,
		MD5:      f.Md5Checksum,
	}, nil
}

// Update replaces the content of an existing file.
func (c *Client) Update(fileID string, r io.Reader, modTime time.Time) (*FileRecord, error) {
	meta := &drive.File{
		ModifiedTime: modTime.UTC().Format(time.RFC3339),
	}

	f, err := c.Service.Files.Update(fileID, meta).
		Media(r).
		Fields(fileFields).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("updating file %s: %w", fileID, err)
	}

	mt, _ := time.Parse(time.RFC3339, f.ModifiedTime)
	return &FileRecord{
		ID:       f.Id,
		Name:     f.Name,
		MimeType: f.MimeType,
		ModTime:  mt,
		Size:     f.Size,
		MD5:      f.Md5Checksum,
	}, nil
}

// Delete permanently deletes a file from Drive.
func (c *Client) Delete(fileID string) error {
	if err := c.Service.Files.Delete(fileID).SupportsAllDrives(true).Do(); err != nil {
		return fmt.Errorf("deleting file %s: %w", fileID, err)
	}
	return nil
}

// Trash moves a file to the Drive trash.
func (c *Client) Trash(fileID string) error {
	_, err := c.Service.Files.Update(fileID, &drive.File{Trashed: true}).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return fmt.Errorf("trashing file %s: %w", fileID, err)
	}
	return nil
}

// CreateFolder creates a new folder in the specified parent.
func (c *Client) CreateFolder(parentID, name string) (string, error) {
	meta := &drive.File{
		Name:     name,
		MimeType: "application/vnd.google-apps.folder",
		Parents:  []string{parentID},
	}

	f, err := c.Service.Files.Create(meta).
		Fields("id").
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return "", fmt.Errorf("creating folder %s: %w", name, err)
	}

	slog.Debug("created remote folder", "name", name, "id", f.Id)
	return f.Id, nil
}

// GetFileMetadata retrieves metadata for a single file.
func (c *Client) GetFileMetadata(fileID string) (*FileRecord, error) {
	f, err := c.Service.Files.Get(fileID).
		Fields(fileFields).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("getting file metadata %s: %w", fileID, err)
	}

	modTime, _ := time.Parse(time.RFC3339, f.ModifiedTime)
	return &FileRecord{
		ID:       f.Id,
		Name:     f.Name,
		MimeType: f.MimeType,
		ModTime:  modTime,
		Size:     f.Size,
		MD5:      f.Md5Checksum,
	}, nil
}

// IsNotFound checks if an error is a Google API 404.
func IsNotFound(err error) bool {
	if apiErr, ok := err.(*googleapi.Error); ok {
		return apiErr.Code == 404
	}
	return false
}
