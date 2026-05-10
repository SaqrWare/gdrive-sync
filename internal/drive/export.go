package drive

import (
	"fmt"
	"io"
	"path/filepath"
)

// Google Docs MIME type to export MIME type and file extension mapping.
var DefaultExportMap = map[string]struct {
	MimeType  string
	Extension string
}{
	"application/vnd.google-apps.document": {
		MimeType:  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		Extension: ".docx",
	},
	"application/vnd.google-apps.spreadsheet": {
		MimeType:  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Extension: ".xlsx",
	},
	"application/vnd.google-apps.presentation": {
		MimeType:  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		Extension: ".pptx",
	},
	"application/vnd.google-apps.drawing": {
		MimeType:  "image/svg+xml",
		Extension: ".svg",
	},
}

// Export downloads a Google Docs file in the specified export format.
func (c *Client) Export(fileID, exportMimeType string) (io.ReadCloser, error) {
	resp, err := c.Service.Files.Export(fileID, exportMimeType).Download()
	if err != nil {
		return nil, fmt.Errorf("exporting file %s as %s: %w", fileID, exportMimeType, err)
	}
	return resp.Body, nil
}

// ExportExtension returns the file extension for a given Google MIME type.
func ExportExtension(googleMimeType string) string {
	if info, ok := DefaultExportMap[googleMimeType]; ok {
		return info.Extension
	}
	return ""
}

// ExportMimeType returns the export MIME type for a given Google MIME type.
func ExportMimeType(googleMimeType string) string {
	if info, ok := DefaultExportMap[googleMimeType]; ok {
		return info.MimeType
	}
	return ""
}

// LocalNameForGoogleDoc returns the local filename for a Google Doc,
// appending the appropriate extension.
func LocalNameForGoogleDoc(name, googleMimeType string) string {
	ext := ExportExtension(googleMimeType)
	if ext == "" {
		return name
	}
	// Don't double-add the extension
	if filepath.Ext(name) == ext {
		return name
	}
	return name + ext
}
