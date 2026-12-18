package deletion

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// ImportedTaskLogID is the stable idempotency key shared by the importer and log cleanup.
func ImportedTaskLogID(taskID, phase string, startedAt int64, lineOrdinal int, contentHash string) string {
	h := sha256.New()
	for _, value := range []string{
		"imported_task_log", taskID, phase, strconv.FormatInt(startedAt, 10),
		strconv.Itoa(lineOrdinal), contentHash,
	} {
		_, _ = h.Write([]byte(value))
		_, _ = h.Write([]byte{0})
	}
	return "imp_" + hex.EncodeToString(h.Sum(nil))
}

// ImportedVisibleText is the exact user-visible text persisted in an imported record.
func ImportedVisibleText(user, reply string) string {
	user = strings.TrimSpace(user)
	reply = strings.TrimSpace(reply)
	switch {
	case user != "" && reply != "":
		return user + "\n\n" + reply
	case user != "":
		return user
	default:
		return reply
	}
}
