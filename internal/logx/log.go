// Package logx configures a file based slog logger. A TUI must never write
// logs to stdout/stderr because that corrupts the screen.
package logx

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// Setup configures the default slog logger to write into a log file and
// returns the file path. When debug is false only warnings and errors are
// recorded.
func Setup(debug bool) string {
	dir := StateDir()
	_ = os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "argutui.log")
	var w io.Writer = io.Discard
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		w = f
	}
	level := slog.LevelWarn
	if debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})))
	return path
}

// StateDir returns the directory used for logs and other state.
func StateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "argutui")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	return filepath.Join(home, ".local", "state", "argutui")
}
