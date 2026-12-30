package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gray0128/memctl/internal/memerr"
)

// InstructionsMode controls which embedded instruction block is emitted at
// SessionStart / context injection.
type InstructionsMode string

const (
	InstructionsModeFull    InstructionsMode = "full"
	InstructionsModeMinimal InstructionsMode = "minimal"
	InstructionsModeNone    InstructionsMode = "none"
)

// maxLocalConfigBytes bounds $STATE/config.json to prevent reading an
// arbitrarily large file on the SessionStart hook path.
const maxLocalConfigBytes = 64 << 10

// LocalConfig holds optional machine-local runtime preferences stored at
// $STATE/config.json (outside the Git memory repository and untouched by
// `memctl install` or `memctl update`).
type LocalConfig struct {
	Instructions string `json:"instructions,omitempty"`
}

// ConfigPath returns the machine-local runtime configuration path under
// stateDir.
func ConfigPath(stateDir string) string {
	return filepath.Join(stateDir, "config.json")
}

// LoadLocalConfig reads $STATE/config.json when present. A missing file (or an
// empty stateDir) returns the zero LocalConfig, false, nil.
func LoadLocalConfig(stateDir string) (LocalConfig, bool, error) {
	if strings.TrimSpace(stateDir) == "" {
		return LocalConfig{}, false, nil
	}
	path := ConfigPath(stateDir)
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return LocalConfig{}, false, nil
		}
		return LocalConfig{}, false, memerr.Wrap(memerr.IOFailed, err, "cannot read local config %s", path)
	}
	if !info.Mode().IsRegular() {
		return LocalConfig{}, false, memerr.New(memerr.InvalidArgument, "local config %s is not a regular file", path)
	}
	if info.Size() > maxLocalConfigBytes {
		return LocalConfig{}, false, memerr.New(memerr.LimitExceeded, "local config %s exceeds %d bytes", path, maxLocalConfigBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return LocalConfig{}, false, nil
		}
		return LocalConfig{}, false, memerr.Wrap(memerr.IOFailed, err, "cannot read local config %s", path)
	}
	var cfg LocalConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return LocalConfig{}, false, memerr.Wrap(memerr.InvalidArgument, err, "local config %s is not valid JSON", path)
	}
	return cfg, true, nil
}

// ParseInstructionsMode parses a case-insensitive instructions profile name.
func ParseInstructionsMode(raw string) (InstructionsMode, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(InstructionsModeFull):
		return InstructionsModeFull, true
	case string(InstructionsModeMinimal):
		return InstructionsModeMinimal, true
	case string(InstructionsModeNone):
		return InstructionsModeNone, true
	default:
		return "", false
	}
}

// ResolveInstructionsMode selects the effective instructions mode with
// precedence: explicit flagVal > envVal > $STATE/config.json > full.
//
// An invalid explicit flagVal or envVal returns a non-nil error. A corrupt
// config.json or invalid `instructions` value inside it falls back to
// InstructionsModeFull with a non-empty warning so a local typo never breaks
// automatic SessionStart hooks.
func ResolveInstructionsMode(flagVal, envVal, stateDir string) (InstructionsMode, string, error) {
	if trimmed := strings.TrimSpace(flagVal); trimmed != "" {
		mode, ok := ParseInstructionsMode(trimmed)
		if !ok {
			return "", "", memerr.New(memerr.InvalidArgument,
				"invalid --instructions value %q; want full, minimal, or none", trimmed)
		}
		return mode, "", nil
	}
	if trimmed := strings.TrimSpace(envVal); trimmed != "" {
		mode, ok := ParseInstructionsMode(trimmed)
		if !ok {
			return "", "", memerr.New(memerr.InvalidArgument,
				"invalid AGENT_MEMORY_INSTRUCTIONS value %q; want full, minimal, or none", trimmed)
		}
		return mode, "", nil
	}

	cfg, ok, err := LoadLocalConfig(stateDir)
	if err != nil {
		return InstructionsModeFull, fmt.Sprintf("ignoring unreadable local config %s (%v); using full instructions", ConfigPath(stateDir), err), nil
	}
	if !ok || strings.TrimSpace(cfg.Instructions) == "" {
		return InstructionsModeFull, "", nil
	}
	mode, valid := ParseInstructionsMode(cfg.Instructions)
	if !valid {
		return InstructionsModeFull, fmt.Sprintf("ignoring invalid instructions mode %q in %s (want full, minimal, or none); using full instructions", cfg.Instructions, ConfigPath(stateDir)), nil
	}
	return mode, "", nil
}
