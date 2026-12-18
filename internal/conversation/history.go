package conversation

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// HistoryArchiveRecord is one user-visible committed record exposed to the derived history index.
type HistoryArchiveRecord struct {
	SessionRef string
	Access     string
	ID         string
	Epoch      uint64
	Seq        uint64
	Time       int64
	Project    string
	Text       string
}

// HistoryArchiveScan is a best-effort authoritative snapshot. Failed sessions are not treated as
// deleted, so one corrupt archive cannot cause indexed history to be removed.
type HistoryArchiveScan struct {
	Records []HistoryArchiveRecord
	Sources map[string]uint64
	Failed  map[string]error
}

// ScanHistoryArchives reads committed records without creating or mutating archive directories.
func ScanHistoryArchives() (HistoryArchiveScan, error) {
	root := archiveRoot(nil)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return HistoryArchiveScan{
				Sources: map[string]uint64{},
				Failed:  map[string]error{},
			}, nil
		}
		return HistoryArchiveScan{}, err
	}
	out := HistoryArchiveScan{
		Sources: make(map[string]uint64),
		Failed:  make(map[string]error),
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		sessionDir := filepath.Join(root, entry.Name())
		release, lockErr := filelockSession(sessionDir)
		if lockErr != nil {
			out.Failed[entry.Name()] = lockErr
			continue
		}
		state, ok, stateErr := readArchiveState(sessionDir)
		if stateErr != nil {
			release()
			out.Failed[entry.Name()] = stateErr
			continue
		}
		if !ok {
			release()
			continue
		}
		records, scanErr := scanArchiveLocked(sessionDir, state, false)
		release()
		if scanErr != nil {
			out.Failed[entry.Name()] = scanErr
			continue
		}
		var maxSeq uint64
		for _, turn := range records {
			if turn.ID == "" {
				continue
			}
			if turn.Seq > maxSeq {
				maxSeq = turn.Seq
			}
			access := turn.HistoryAccess
			if access != "group" {
				access = "private"
			}
			ref := turn.HistoryRef
			if ref == "" {
				ref = entry.Name()
			}
			out.Records = append(out.Records, HistoryArchiveRecord{
				SessionRef: ref,
				Access:     access,
				ID:         turn.ID,
				Epoch:      turn.Epoch,
				Seq:        turn.Seq,
				Time:       turn.TS,
				Project:    historyProject(turn),
				Text:       historyText(turn),
			})
		}
		out.Sources[entry.Name()] = maxSeq
	}
	return out, nil
}

func filelockSession(dir string) (func(), error) {
	return filelock.Lock(dataLockPath(dir), archiveLockTimeout)
}

func historyProject(turn Turn) string {
	projects := make([]string, 0, len(turn.Projects))
	for _, value := range turn.Projects {
		value = strings.TrimSpace(value)
		if value == "" || strings.HasPrefix(value, "__") {
			continue
		}
		projects = appendUniqueString(projects, value)
	}
	if len(projects) == 1 {
		return projects[0]
	}
	if len(projects) > 1 {
		return ""
	}
	if turn.Project != nil {
		value := strings.TrimSpace(*turn.Project)
		if value != "" && !strings.HasPrefix(value, "__") {
			return value
		}
	}
	return ""
}

func historyText(turn Turn) string {
	switch {
	case turn.User != "" && turn.Assistant != "":
		return turn.User + "\n\n" + turn.Assistant
	case turn.User != "":
		return turn.User
	default:
		return turn.Assistant
	}
}

func appendUniqueString(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
