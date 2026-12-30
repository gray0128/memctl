package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/memerr"
)

func TestParseInstructionsMode(t *testing.T) {
	t.Parallel()
	valid := []struct {
		in   string
		want InstructionsMode
	}{
		{"full", InstructionsModeFull},
		{" FULL ", InstructionsModeFull},
		{"minimal", InstructionsModeMinimal},
		{"Minimal", InstructionsModeMinimal},
		{"none", InstructionsModeNone},
		{"\tNONE\n", InstructionsModeNone},
	}
	for _, tc := range valid {
		got, ok := ParseInstructionsMode(tc.in)
		if !ok || got != tc.want {
			t.Errorf("ParseInstructionsMode(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "compact", "off", "0", "false"} {
		if got, ok := ParseInstructionsMode(bad); ok || got != "" {
			t.Errorf("ParseInstructionsMode(%q) = (%q, %v), want (\"\", false)", bad, got, ok)
		}
	}
}

func TestLoadLocalConfig(t *testing.T) {
	t.Parallel()

	t.Run("missing file", func(t *testing.T) {
		dir := t.TempDir()
		cfg, ok, err := LoadLocalConfig(dir)
		if err != nil || ok || cfg != (LocalConfig{}) {
			t.Fatalf("LoadLocalConfig(missing) = (%+v, %v, %v), want zero/false/nil", cfg, ok, err)
		}
	})

	t.Run("empty stateDir", func(t *testing.T) {
		cfg, ok, err := LoadLocalConfig("")
		if err != nil || ok || cfg != (LocalConfig{}) {
			t.Fatalf("LoadLocalConfig(empty) = (%+v, %v, %v), want zero/false/nil", cfg, ok, err)
		}
	})

	t.Run("valid json", func(t *testing.T) {
		dir := t.TempDir()
		wantPath := filepath.Join(dir, "config.json")
		if got := ConfigPath(dir); got != wantPath {
			t.Fatalf("ConfigPath = %q, want %q", got, wantPath)
		}
		if err := os.WriteFile(wantPath, []byte(`{"instructions":"minimal"}`), 0o600); err != nil {
			t.Fatalf("write config.json: %v", err)
		}
		cfg, ok, err := LoadLocalConfig(dir)
		if err != nil || !ok || cfg.Instructions != "minimal" {
			t.Fatalf("LoadLocalConfig(valid) = (%+v, %v, %v), want minimal/true/nil", cfg, ok, err)
		}
	})

	t.Run("corrupt json returns error", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(ConfigPath(dir), []byte(`{"instructions":`), 0o600); err != nil {
			t.Fatalf("write corrupt config.json: %v", err)
		}
		_, ok, err := LoadLocalConfig(dir)
		if err == nil || ok {
			t.Fatalf("LoadLocalConfig(corrupt) = (ok=%v, err=%v), want false and non-nil error", ok, err)
		}
	})
}

func TestResolveInstructionsMode(t *testing.T) {
	t.Parallel()

	t.Run("missing config defaults to full with no warning", func(t *testing.T) {
		mode, warn, err := ResolveInstructionsMode("", "", t.TempDir())
		if err != nil || warn != "" || mode != InstructionsModeFull {
			t.Fatalf("ResolveInstructionsMode = (%q, %q, %v), want (full, \"\", nil)", mode, warn, err)
		}
	})

	t.Run("precedence flag > env > config > full", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(ConfigPath(dir), []byte(`{"instructions":"minimal"}`), 0o600); err != nil {
			t.Fatalf("write config.json: %v", err)
		}

		// Config wins over default.
		mode, warn, err := ResolveInstructionsMode("", "", dir)
		if err != nil || warn != "" || mode != InstructionsModeMinimal {
			t.Fatalf("config only = (%q, %q, %v), want (minimal, \"\", nil)", mode, warn, err)
		}

		// Env wins over config.
		mode, warn, err = ResolveInstructionsMode("", "none", dir)
		if err != nil || warn != "" || mode != InstructionsModeNone {
			t.Fatalf("env over config = (%q, %q, %v), want (none, \"\", nil)", mode, warn, err)
		}

		// Flag wins over env and config.
		mode, warn, err = ResolveInstructionsMode("full", "none", dir)
		if err != nil || warn != "" || mode != InstructionsModeFull {
			t.Fatalf("flag over env+config = (%q, %q, %v), want (full, \"\", nil)", mode, warn, err)
		}
	})

	t.Run("empty instructions field in config defaults cleanly", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(ConfigPath(dir), []byte(`{}`), 0o600); err != nil {
			t.Fatalf("write config.json: %v", err)
		}
		mode, warn, err := ResolveInstructionsMode("", "", dir)
		if err != nil || warn != "" || mode != InstructionsModeFull {
			t.Fatalf("empty config = (%q, %q, %v), want (full, \"\", nil)", mode, warn, err)
		}
	})

	t.Run("corrupt config falls back to full with warning", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(ConfigPath(dir), []byte(`{not valid json`), 0o600); err != nil {
			t.Fatalf("write config.json: %v", err)
		}
		mode, warn, err := ResolveInstructionsMode("", "", dir)
		if err != nil || mode != InstructionsModeFull || warn == "" {
			t.Fatalf("corrupt config = (%q, %q, %v), want (full, non-empty warning, nil)", mode, warn, err)
		}
	})

	t.Run("invalid instructions value in config falls back to full with warning", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(ConfigPath(dir), []byte(`{"instructions":"brief"}`), 0o600); err != nil {
			t.Fatalf("write config.json: %v", err)
		}
		mode, warn, err := ResolveInstructionsMode("", "", dir)
		if err != nil || mode != InstructionsModeFull || !strings.Contains(warn, "brief") {
			t.Fatalf("invalid config value = (%q, %q, %v), want (full, warning mentioning brief, nil)", mode, warn, err)
		}
	})

	t.Run("invalid flag returns error", func(t *testing.T) {
		_, _, err := ResolveInstructionsMode("bogus", "minimal", t.TempDir())
		if ce, ok := memerr.As(err); !ok || ce.Code != memerr.InvalidArgument {
			t.Fatalf("invalid flag err = %v, want INVALID_ARGUMENT", err)
		}
	})

	t.Run("invalid env returns error", func(t *testing.T) {
		_, _, err := ResolveInstructionsMode("", "bogus", t.TempDir())
		if ce, ok := memerr.As(err); !ok || ce.Code != memerr.InvalidArgument {
			t.Fatalf("invalid env err = %v, want INVALID_ARGUMENT", err)
		}
	})

	t.Run("valid flag bypasses corrupt config without warning", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(ConfigPath(dir), []byte(`{broken`), 0o600); err != nil {
			t.Fatalf("write config.json: %v", err)
		}
		mode, warn, err := ResolveInstructionsMode("minimal", "", dir)
		if err != nil || warn != "" || mode != InstructionsModeMinimal {
			t.Fatalf("flag bypassing corrupt config = (%q, %q, %v), want (minimal, \"\", nil)", mode, warn, err)
		}
	})
}
