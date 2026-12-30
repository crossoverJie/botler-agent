package webui

import (
	"sync"

	"github.com/crossoverJie/botler-agent/internal/control"
)

// ConfigFileNames are the config files the WebUI may read or edit.
var ConfigFileNames = control.ConfigFileNames

// BackupEntry is one restorable backup.
type BackupEntry = control.BackupEntry

// IsConfigFileName reports whether name is one of the editable config files.
func IsConfigFileName(name string) bool { return control.IsConfigFileName(name) }

// ReadConfigFile returns a config file's raw text ("" when missing/unreadable).
func ReadConfigFile(name string) string { return control.ReadConfigFile(name) }

// WriteConfigFile backs up the current version, then atomically replaces the file.
func WriteConfigFile(name, content string) error { return control.WriteConfigFile(name, content) }

// ListBackups returns the available config backups, newest first.
func ListBackups() []BackupEntry { return control.ListBackups() }

// RestoreBackup copies a listed backup over the live config file.
func RestoreBackup(name, file string) error { return control.RestoreBackup(name, file) }

// schedulesBackend is the process-wide scheduler seam (see SchedulesBackend).
var (
	backendMu sync.RWMutex
	backend   *SchedulesBackend
)

// SetSchedulesBackend wires the scheduler into the WebUI (called once by cmd/botler).
func SetSchedulesBackend(b SchedulesBackend) {
	backendMu.Lock()
	backend = &b
	backendMu.Unlock()
}

func schedulesBackend() (*SchedulesBackend, bool) {
	backendMu.RLock()
	defer backendMu.RUnlock()
	return backend, backend != nil
}
