// Package control contains frontend-neutral operations shared by the legacy WebUI and the
// desktop service API.
package control

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
)

// ConfigFileNames are the config files the control layer may read or edit.
var ConfigFileNames = []string{".env", "system-prompt.md", "schedules.json"}

// BackupEntry is one restorable config backup.
type BackupEntry struct {
	Name  string `json:"name"`
	File  string `json:"file"`
	TS    int64  `json:"ts"`
	Bytes int64  `json:"bytes"`
}

func configFilePath(name string) string {
	if name == "schedules.json" {
		return config.C().SchedulesFile
	}
	return filepath.Join(config.UserConfigDir(), name)
}

// IsConfigFileName reports whether name is an editable config file.
func IsConfigFileName(name string) bool {
	for _, n := range ConfigFileNames {
		if n == name {
			return true
		}
	}
	return false
}

// ReadConfigFileState returns a config file's raw text and whether it could be read.
func ReadConfigFileState(name string) (string, bool) {
	raw, err := os.ReadFile(configFilePath(name))
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// ReadConfigFile returns a config file's raw text ("" when missing or unreadable).
func ReadConfigFile(name string) string {
	raw, _ := ReadConfigFileState(name)
	return raw
}

// WriteConfigFile backs up the current version, then atomically replaces the file.
func WriteConfigFile(name, content string) error {
	if !IsConfigFileName(name) {
		return fmt.Errorf("invalid config file name: %s", name)
	}
	target := configFilePath(name)
	if _, err := config.BackupConfigFile(name, target); err != nil {
		return err
	}
	return config.WriteFileAtomic(target, []byte(content), 0o600)
}

// ListBackups returns the available config backups, newest first.
func ListBackups() []BackupEntry {
	out := []BackupEntry{}
	entries, err := os.ReadDir(config.ConfigBackupDir())
	if err != nil {
		return out
	}
	for _, e := range entries {
		name, file := e.Name(), e.Name()
		if !config.ConfigBackupNameRe.MatchString(file) {
			continue
		}
		tsPart := file[lastDot(file)+1:]
		cfgName := file[:lastDot(file)]
		ts, err := time.ParseInLocation("20060102T150405", tsPart, time.Local)
		var tsMs int64
		if err == nil {
			tsMs = ts.UnixMilli()
		}
		var bytes int64
		if info, err := e.Info(); err == nil {
			bytes = info.Size()
		}
		out = append(out, BackupEntry{Name: cfgName, File: name, TS: tsMs, Bytes: bytes})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS > out[j].TS })
	return out
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

// RestoreBackup copies a listed backup over the live config file after snapshotting the current
// file. File and backup names are strictly validated to prevent path traversal.
func RestoreBackup(name, file string) error {
	if !IsConfigFileName(name) {
		return fmt.Errorf("invalid config file name: %s", name)
	}
	if !config.ConfigBackupNameRe.MatchString(file) {
		return fmt.Errorf("invalid backup file name: %s", file)
	}
	if len(file) <= len(name) || file[:len(name)+1] != name+"." {
		return fmt.Errorf("backup %s does not belong to %s", file, name)
	}
	src := filepath.Join(config.ConfigBackupDir(), file)
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.New("backup not found")
		}
		return err
	}
	canonDir := config.ConfigBackupDir()
	if real, err := filepath.EvalSymlinks(config.ConfigBackupDir()); err == nil {
		canonDir = real
	}
	if filepath.Dir(resolved) != canonDir {
		return errors.New("backup path traversal rejected")
	}
	body, err := os.ReadFile(resolved)
	if err != nil {
		return errors.New("backup not found")
	}
	target := configFilePath(name)
	if _, err := config.BackupConfigFile(name, target); err != nil {
		return err
	}
	return config.WriteFileAtomic(target, body, 0o600)
}
