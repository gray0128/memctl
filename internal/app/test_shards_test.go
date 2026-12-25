package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestIntegrationShardManifestMatchesTests(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	testsDir := filepath.Join(root, "tests", "integration")
	manifestPath := filepath.Join(root, "scripts", "test-shards.txt")

	actual, err := scanIntegrationTestNames(testsDir)
	if err != nil {
		t.Fatalf("scan integration tests: %v", err)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestPath, err)
	}
	if err := validateShardManifest(actual, string(raw)); err != nil {
		t.Fatalf("scripts/test-shards.txt is out of sync with tests/integration:\n%v\nRun scripts/balance-test-shards.sh to regenerate it.", err)
	}
}

func TestValidateShardManifestBoundaries(t *testing.T) {
	t.Parallel()
	actual := map[string]struct{}{
		"TestAlpha": {},
		"TestBeta":  {},
		"TestGamma": {},
	}
	cases := []struct {
		name      string
		manifest  string
		wantErr   bool
		errSubstr []string
	}{
		{
			name:     "valid_manifest_with_comments_and_blanks",
			manifest: "# comment\n\nTestAlpha 1\nTestBeta 2\nTestGamma 1\n",
			wantErr:  false,
		},
		{
			name:      "missing_test_rejected",
			manifest:  "TestAlpha 1\nTestBeta 2\n",
			wantErr:   true,
			errSubstr: []string{"missing", "TestGamma"},
		},
		{
			name:      "stale_test_rejected",
			manifest:  "TestAlpha 1\nTestBeta 2\nTestGamma 1\nTestDeleted 2\n",
			wantErr:   true,
			errSubstr: []string{"stale", "TestDeleted"},
		},
		{
			name:      "duplicate_entry_rejected",
			manifest:  "TestAlpha 1\nTestAlpha 2\nTestBeta 2\nTestGamma 1\n",
			wantErr:   true,
			errSubstr: []string{"duplicate", "TestAlpha"},
		},
		{
			name:      "invalid_shard_number_rejected",
			manifest:  "TestAlpha 0\nTestBeta 1\nTestGamma 1\n",
			wantErr:   true,
			errSubstr: []string{"invalid shard", "TestAlpha"},
		},
		{
			name:      "non_numeric_shard_rejected",
			manifest:  "TestAlpha one\nTestBeta 1\nTestGamma 1\n",
			wantErr:   true,
			errSubstr: []string{"invalid shard", "TestAlpha"},
		},
		{
			name:      "malformed_field_count_rejected",
			manifest:  "TestAlpha 1 extra\nTestBeta 1\nTestGamma 1\n",
			wantErr:   true,
			errSubstr: []string{"expected '<test-name> <shard>'"},
		},
		{
			name:      "empty_shard_gap_rejected",
			manifest:  "TestAlpha 1\nTestBeta 3\nTestGamma 1\n",
			wantErr:   true,
			errSubstr: []string{"shard 2 is empty"},
		},
		{
			name:      "empty_manifest_rejected",
			manifest:  "# only comments\n\n",
			wantErr:   true,
			errSubstr: []string{"empty"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := validateShardManifest(actual, tc.manifest)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				for _, sub := range tc.errSubstr {
					if !strings.Contains(err.Error(), sub) {
						t.Errorf("error %q missing substring %q", err.Error(), sub)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func scanIntegrationTestNames(dir string) (map[string]struct{}, error) {
	fset := token.NewFileSet()
	names := make(map[string]struct{})
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			name := fn.Name.Name
			if !strings.HasPrefix(name, "Test") || name == "TestMain" {
				continue
			}
			if !hasSingleTestingTParam(fn.Type) {
				continue
			}
			names[name] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

func hasSingleTestingTParam(ft *ast.FuncType) bool {
	if ft == nil || ft.Params == nil || len(ft.Params.List) != 1 {
		return false
	}
	field := ft.Params.List[0]
	if len(field.Names) > 1 {
		return false
	}
	star, ok := field.Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	return pkg.Name == "testing" && sel.Sel.Name == "T"
}

func validateShardManifest(actual map[string]struct{}, manifest string) error {
	var errs []string
	assigned := make(map[string]int)
	shardCounts := make(map[int]int)
	maxShard := 0

	lines := strings.Split(strings.ReplaceAll(manifest, "\r\n", "\n"), "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			errs = append(errs, fmt.Sprintf("line %d: expected '<test-name> <shard>', got %q", i+1, line))
			continue
		}
		name := fields[0]
		shard, err := strconv.Atoi(fields[1])
		if err != nil || shard < 1 {
			errs = append(errs, fmt.Sprintf("line %d: invalid shard %q for %s (must be a positive integer)", i+1, fields[1], name))
			continue
		}
		if prev, dup := assigned[name]; dup {
			errs = append(errs, fmt.Sprintf("line %d: duplicate entry for %s (already in shard %d)", i+1, name, prev))
			continue
		}
		assigned[name] = shard
		shardCounts[shard]++
		if shard > maxShard {
			maxShard = shard
		}
	}

	if len(assigned) == 0 && len(errs) == 0 {
		return fmt.Errorf("manifest is empty")
	}

	if maxShard >= 1 {
		for s := 1; s <= maxShard; s++ {
			if shardCounts[s] == 0 {
				errs = append(errs, fmt.Sprintf("shard %d is empty (shards must be contiguous 1..%d)", s, maxShard))
			}
		}
	}

	var missing []string
	for name := range actual {
		if _, ok := assigned[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		errs = append(errs, fmt.Sprintf("missing from manifest (%d): %s", len(missing), strings.Join(missing, ", ")))
	}

	var stale []string
	for name := range assigned {
		if _, ok := actual[name]; !ok {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		errs = append(errs, fmt.Sprintf("stale entries not found in tests/integration (%d): %s", len(stale), strings.Join(stale, ", ")))
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}
