package sync

import "time"

// ActionType represents the kind of sync action to take.
type ActionType int

const (
	ActionNone         ActionType = iota
	ActionUpload                  // local → remote
	ActionDownload                // remote → local
	ActionDeleteLocal             // remove local file
	ActionDeleteRemote            // remove remote file
	ActionConflict                // both sides changed
	ActionRemoveState             // clean up orphaned state
)

func (a ActionType) String() string {
	switch a {
	case ActionNone:
		return "none"
	case ActionUpload:
		return "upload"
	case ActionDownload:
		return "download"
	case ActionDeleteLocal:
		return "delete-local"
	case ActionDeleteRemote:
		return "delete-remote"
	case ActionConflict:
		return "conflict"
	case ActionRemoveState:
		return "remove-state"
	default:
		return "unknown"
	}
}

// LocalFile represents a file found on the local filesystem.
type LocalFile struct {
	RelativePath string
	ModTime      time.Time
	Size         int64
	MD5          string
	IsDir        bool
}

// RemoteFile represents a file found on Google Drive.
type RemoteFile struct {
	RelativePath   string
	ID             string
	ModTime        time.Time
	Size           int64
	MD5            string
	MimeType       string
	IsGoogleDoc    bool
	GoogleMimeType string
	IsDir          bool
}

// SyncAction describes a single sync operation to perform.
type SyncAction struct {
	Type         ActionType
	RelativePath string
	Local        *LocalFile
	Remote       *RemoteFile
	State        *StateRecord
}

// ComputeActions performs a three-way diff between local files, remote files,
// and the last-known sync state, returning the list of actions needed.
func ComputeActions(local map[string]*LocalFile, remote map[string]*RemoteFile, state map[string]*StateRecord) []SyncAction {
	// Collect all unique paths
	allPaths := make(map[string]struct{})
	for p := range local {
		allPaths[p] = struct{}{}
	}
	for p := range remote {
		allPaths[p] = struct{}{}
	}
	for p := range state {
		allPaths[p] = struct{}{}
	}

	var actions []SyncAction

	for path := range allPaths {
		l := local[path]
		r := remote[path]
		s := state[path]

		action := diffOne(path, l, r, s)
		if action.Type != ActionNone {
			actions = append(actions, action)
		}
	}

	return actions
}

func diffOne(path string, l *LocalFile, r *RemoteFile, s *StateRecord) SyncAction {
	action := SyncAction{
		RelativePath: path,
		Local:        l,
		Remote:       r,
		State:        s,
	}

	hasLocal := l != nil
	hasRemote := r != nil
	hasState := s != nil

	switch {
	// No state (new files)
	case !hasState && hasLocal && !hasRemote:
		action.Type = ActionUpload
	case !hasState && !hasLocal && hasRemote:
		action.Type = ActionDownload
	case !hasState && hasLocal && hasRemote:
		// Both new — if content matches, just record state; otherwise conflict
		if contentMatch(l, r) {
			action.Type = ActionNone
		} else {
			action.Type = ActionConflict
		}

	// Has state, both exist
	case hasState && hasLocal && hasRemote:
		localChanged := isLocalChanged(l, s)
		remoteChanged := isRemoteChanged(r, s)
		switch {
		case !localChanged && !remoteChanged:
			action.Type = ActionNone
		case localChanged && !remoteChanged:
			action.Type = ActionUpload
		case !localChanged && remoteChanged:
			action.Type = ActionDownload
		case localChanged && remoteChanged:
			// Both changed — if they ended up the same, no action needed
			if contentMatch(l, r) {
				action.Type = ActionNone
			} else {
				action.Type = ActionConflict
			}
		}

	// Has state, one side deleted
	case hasState && !hasLocal && hasRemote:
		if isRemoteChanged(r, s) {
			// Local deleted but remote was modified — conflict
			action.Type = ActionConflict
		} else {
			action.Type = ActionDeleteRemote
		}
	case hasState && hasLocal && !hasRemote:
		if isLocalChanged(l, s) {
			// Remote deleted but local was modified — conflict
			action.Type = ActionConflict
		} else {
			action.Type = ActionDeleteLocal
		}

	// Has state, both deleted
	case hasState && !hasLocal && !hasRemote:
		action.Type = ActionRemoveState
	}

	return action
}

// isLocalChanged checks if a local file differs from its last-synced state.
func isLocalChanged(l *LocalFile, s *StateRecord) bool {
	if l.MD5 != "" && s.LocalMD5 != "" {
		return l.MD5 != s.LocalMD5
	}
	// Fall back to size + mod time comparison
	if l.Size != s.LocalSize {
		return true
	}
	return !l.ModTime.Truncate(time.Second).Equal(s.LocalModTime.Truncate(time.Second))
}

// isRemoteChanged checks if a remote file differs from its last-synced state.
func isRemoteChanged(r *RemoteFile, s *StateRecord) bool {
	if r.MD5 != "" && s.RemoteMD5 != "" {
		return r.MD5 != s.RemoteMD5
	}
	// For Google Docs (no MD5), compare mod time
	return !r.ModTime.Truncate(time.Second).Equal(s.RemoteModTime.Truncate(time.Second))
}

// contentMatch checks if a local and remote file have the same content.
func contentMatch(l *LocalFile, r *RemoteFile) bool {
	if l.MD5 != "" && r.MD5 != "" {
		return l.MD5 == r.MD5
	}
	return l.Size == r.Size
}
