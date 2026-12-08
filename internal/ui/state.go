package ui

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/Jack200062/ArguTUI/v2/internal/logx"
)

// uiState is persisted between runs.
type uiState struct {
	LastContext string `json:"lastContext,omitempty"`
}

func statePath() string { return filepath.Join(logx.StateDir(), "state.json") }

func loadState() uiState {
	var s uiState
	if b, err := os.ReadFile(statePath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func saveState(s uiState) {
	_ = os.MkdirAll(filepath.Dir(statePath()), 0o700)
	if b, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(statePath(), b, 0o600)
	}
}
