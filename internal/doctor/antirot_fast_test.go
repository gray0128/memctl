package doctor

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gray0128/memctl/internal/vault"
)

func TestCheckEntryAnchorsFast(t *testing.T) {
	ws := t.TempDir()
	pkgDir := filepath.Join(ws, "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir pkg: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "a.go"), []byte("package pkg\n\nfunc LiveFn() {}\n"), 0o644); err != nil {
		t.Fatalf("write a.go: %v", err)
	}

	entry := vault.MemoryEntry{
		Anchors: []string{
			"pkg/a.go#LiveFn",
			"pkg/a.go#RemovedFn",
			"pkg/missing.go",
			"!legacy/old.go",
			"!pkg/a.go#RemovedCondition",
		},
		FactText: "check `pkg/a.go#LiveFn`, `pkg/a.go#GoneBacktick`, `pkg/nope.go`, and `unknownroot/foo.go`",
	}

	got := CheckEntryAnchorsFast(ws, entry)
	want := []string{
		"pkg/a.go#RemovedFn",
		"pkg/missing.go",
		"pkg/a.go#GoneBacktick",
		"pkg/nope.go",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CheckEntryAnchorsFast() = %v, want %v", got, want)
	}

	// Empty workspace returns nil without error.
	if res := CheckEntryAnchorsFast("", entry); res != nil {
		t.Fatalf("empty ws: got %v, want nil", res)
	}
}
