package sync

import (
	"testing"
	"time"
)

var t0 = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
var t1 = time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)

func TestComputeActions(t *testing.T) {
	tests := []struct {
		name   string
		local  map[string]*LocalFile
		remote map[string]*RemoteFile
		state  map[string]*StateRecord
		want   map[string]ActionType
	}{
		{
			name: "new local file → upload",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			remote: map[string]*RemoteFile{},
			state:  map[string]*StateRecord{},
			want:   map[string]ActionType{"file.txt": ActionUpload},
		},
		{
			name:  "new remote file → download",
			local: map[string]*LocalFile{},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			state: map[string]*StateRecord{},
			want:  map[string]ActionType{"file.txt": ActionDownload},
		},
		{
			name: "both new, same content → no action",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			state: map[string]*StateRecord{},
			want:  map[string]ActionType{},
		},
		{
			name: "both new, different content → conflict",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 200, MD5: "def"},
			},
			state: map[string]*StateRecord{},
			want:  map[string]ActionType{"file.txt": ActionConflict},
		},
		{
			name:  "neither side changed → no action",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{},
		},
		{
			name: "local changed, remote unchanged → upload",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionUpload},
		},
		{
			name: "remote changed, local unchanged → download",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionDownload},
		},
		{
			name: "both changed, different content → conflict",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 300, MD5: "ghi"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionConflict},
		},
		{
			name: "both changed, same content → no action",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{},
		},
		{
			name:  "local deleted, remote unchanged → delete remote",
			local: map[string]*LocalFile{},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionDeleteRemote},
		},
		{
			name: "remote deleted, local unchanged → delete local",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t0, Size: 100, MD5: "abc"},
			},
			remote: map[string]*RemoteFile{},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionDeleteLocal},
		},
		{
			name:   "both deleted → remove state",
			local:  map[string]*LocalFile{},
			remote: map[string]*RemoteFile{},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionRemoveState},
		},
		{
			name:  "local deleted, remote changed → conflict",
			local: map[string]*LocalFile{},
			remote: map[string]*RemoteFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionConflict},
		},
		{
			name: "remote deleted, local changed → conflict",
			local: map[string]*LocalFile{
				"file.txt": {RelativePath: "file.txt", ModTime: t1, Size: 200, MD5: "def"},
			},
			remote: map[string]*RemoteFile{},
			state: map[string]*StateRecord{
				"file.txt": {RelativePath: "file.txt", LocalModTime: t0, LocalSize: 100, LocalMD5: "abc", RemoteModTime: t0, RemoteMD5: "abc"},
			},
			want: map[string]ActionType{"file.txt": ActionConflict},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actions := ComputeActions(tt.local, tt.remote, tt.state)

			got := make(map[string]ActionType)
			for _, a := range actions {
				if a.Type != ActionNone {
					got[a.RelativePath] = a.Type
				}
			}

			if len(got) != len(tt.want) {
				t.Errorf("got %d actions, want %d\ngot:  %v\nwant: %v", len(got), len(tt.want), got, tt.want)
				return
			}

			for path, wantType := range tt.want {
				gotType, ok := got[path]
				if !ok {
					t.Errorf("missing action for %s, want %s", path, wantType)
					continue
				}
				if gotType != wantType {
					t.Errorf("path %s: got %s, want %s", path, gotType, wantType)
				}
			}
		})
	}
}
