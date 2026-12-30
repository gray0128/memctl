package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain isolates Git configuration once for the whole package so tests that
// do not mutate process-global environment variables can run with t.Parallel().
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "memctl-app-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir for git config isolation: %v\n", err)
		os.Exit(1)
	}
	globalConfig := filepath.Join(dir, "gitconfig")
	// Disable identity auto-detection so tests missing explicit Git author/committer
	// config fail consistently on macOS as well as clean Linux CI runners.
	if err := os.WriteFile(globalConfig, []byte("[user]\n\tuseConfigOnly = true\n"), 0o644); err != nil {
		_ = os.RemoveAll(dir)
		fmt.Fprintf(os.Stderr, "write isolated gitconfig: %v\n", err)
		os.Exit(1)
	}
	envDefaults := map[string]string{
		"GIT_CONFIG_GLOBAL":   globalConfig,
		"GIT_CONFIG_SYSTEM":   filepath.Join(dir, "system-gitconfig"),
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
	}
	for k, v := range envDefaults {
		if err := os.Setenv(k, v); err != nil {
			_ = os.RemoveAll(dir)
			fmt.Fprintf(os.Stderr, "setenv %s: %v\n", k, err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
