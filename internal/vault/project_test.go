package vault

import (
	"reflect"
	"testing"
)

func TestIsProjectNotePath(t *testing.T) {
	tests := []struct {
		name    string
		relPath string
		project string
		want    bool
	}{
		{name: "exact md", relPath: "notes/memctl.md", project: "memctl", want: true},
		{name: "prefix md", relPath: "notes/memctl-release-process.md", project: "memctl", want: true},
		{name: "exact markdown", relPath: "notes/memctl.markdown", project: "memctl", want: true},
		{name: "prefix markdown", relPath: "notes/memctl-ui.markdown", project: "memctl", want: true},
		{name: "leading dot slash", relPath: "./notes/memctl-ops.md", project: "memctl", want: true},
		{name: "case insensitive", relPath: "notes/MemCtl-UI.MD", project: "MEMCTL", want: true},
		{name: "nested under prefixed dir", relPath: "notes/memctl-sub/topic.md", project: "memctl", want: true},
		{name: "similar prefix without hyphen", relPath: "notes/memctl2.md", project: "memctl", want: false},
		{name: "nested without hyphen", relPath: "notes/memctl/topic.md", project: "memctl", want: false},
		{name: "entrypoint", relPath: "MEMORY.md", project: "memctl", want: false},
		{name: "outside notes dir", relPath: "docs/memctl.md", project: "memctl", want: false},
		{name: "non markdown ext", relPath: "notes/memctl.txt", project: "memctl", want: false},
		{name: "empty path", relPath: "", project: "memctl", want: false},
		{name: "empty project", relPath: "notes/memctl.md", project: "", want: false},
		{name: "whitespace project", relPath: "notes/memctl.md", project: "   ", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsProjectNotePath(tc.relPath, tc.project); got != tc.want {
				t.Fatalf("IsProjectNotePath(%q, %q) = %v, want %v", tc.relPath, tc.project, got, tc.want)
			}
		})
	}
}

func TestMatchIndexLine(t *testing.T) {
	linkIdx := NewLinkIndex([]string{
		"MEMORY.md",
		"notes/custom-guide.markdown",
		"notes/cnb-local.md",
		"notes/cnb-cli.md",
		"notes/memctl.md",
		"notes/other.md",
	})

	t.Run("matches project metadata when filename differs", func(t *testing.T) {
		line := "- [[notes/custom-guide]] — Custom architecture notes [project: my-app]"
		matched, targets := MatchIndexLine(line, "my-app", linkIdx)
		if !matched {
			t.Fatal("expected match via [project: my-app]")
		}
		want := []string{"notes/custom-guide.markdown"}
		if !reflect.DeepEqual(targets, want) {
			t.Fatalf("targets = %v, want %v", targets, want)
		}
	})

	t.Run("matches multiple semicolon project tags case-insensitively", func(t *testing.T) {
		line := "- [[notes/cnb-local]] / [[notes/cnb-cli]] — Bridge contracts [owner: ops; Project: Task-Box; project: extra]"
		matched, targets := MatchIndexLine(line, "task-box", linkIdx)
		if !matched {
			t.Fatal("expected match via multi-tag [Project: Task-Box]")
		}
		want := []string{"notes/cnb-local.md", "notes/cnb-cli.md"}
		if !reflect.DeepEqual(targets, want) {
			t.Fatalf("targets = %v, want %v", targets, want)
		}
	})

	t.Run("matches by project note path without metadata", func(t *testing.T) {
		line := "- [[memctl]] — Core notes"
		matched, targets := MatchIndexLine(line, "memctl", nil)
		if !matched {
			t.Fatal("expected match via IsProjectNotePath fallback")
		}
		want := []string{"notes/memctl.md"}
		if !reflect.DeepEqual(targets, want) {
			t.Fatalf("targets = %v, want %v", targets, want)
		}
	})

	t.Run("does not match unrelated line", func(t *testing.T) {
		line := "- [[notes/other]] — Something else [project: another]"
		matched, targets := MatchIndexLine(line, "my-app", linkIdx)
		if matched || len(targets) != 0 {
			t.Fatalf("expected (false, nil), got (%v, %v)", matched, targets)
		}
	})

	t.Run("empty or whitespace project returns false", func(t *testing.T) {
		line := "- [[notes/memctl]] — Core [project: memctl]"
		matched, targets := MatchIndexLine(line, "  ", linkIdx)
		if matched || targets != nil {
			t.Fatalf("expected (false, nil), got (%v, %v)", matched, targets)
		}
	})

	t.Run("invalid target path is ignored safely", func(t *testing.T) {
		line := "- [[../secret]] — Bad path [project: my-app]"
		matched, targets := MatchIndexLine(line, "my-app", linkIdx)
		if !matched {
			t.Fatal("expected match via metadata")
		}
		if len(targets) != 0 {
			t.Fatalf("expected invalid path to be dropped, got %v", targets)
		}
	})
}

func TestProjectIndexFiles(t *testing.T) {
	linkIdx := NewLinkIndex([]string{
		"MEMORY.md",
		"notes/shaogang-electrical-room-monitor.md",
		"notes/dds-prototype-workflow.markdown",
		"notes/dds-extra.md",
		"notes/ignored-outside-index.md",
		"notes/other-project.md",
	})

	memoryRaw := "# Memory\r\n\r\n" +
		"## index\r\n\r\n" +
		"- [[notes/shaogang-electrical-room-monitor]] — Prototype [project: 004-韶钢电气室监控; project: ElectricalRoom]\r\n" +
		"* [[notes/dds-prototype-workflow]] — Workflow [project: dds; project: ddsat]\r\n" +
		"+ [[notes/dds-extra]] — Extra notes without tag\r\n" +
		"- [[MEMORY.md]] — Self link [project: dds]\r\n" +
		"- [[notes/other-project]] — Other [project: unrelated]\r\n\r\n" +
		"## Working preferences\r\n\r\n" +
		"- [[notes/ignored-outside-index]] — Mentioned outside index [project: dds]\r\n"

	t.Run("collects files via project tag where filename differs", func(t *testing.T) {
		got := ProjectIndexFiles(memoryRaw, "ElectricalRoom", linkIdx)
		want := map[string]bool{
			"notes/shaogang-electrical-room-monitor.md": true,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ProjectIndexFiles = %v, want %v", got, want)
		}
	})

	t.Run("collects both tag-matched and path-matched files and excludes MEMORY.md and outside sections", func(t *testing.T) {
		got := ProjectIndexFiles(memoryRaw, "dds", linkIdx)
		want := map[string]bool{
			"notes/dds-prototype-workflow.markdown": true,
			"notes/dds-extra.md":                    true,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ProjectIndexFiles = %v, want %v", got, want)
		}
	})

	t.Run("empty memory or project returns empty map", func(t *testing.T) {
		if got := ProjectIndexFiles("", "dds", linkIdx); len(got) != 0 {
			t.Fatalf("expected empty map, got %v", got)
		}
		if got := ProjectIndexFiles(memoryRaw, "  ", linkIdx); len(got) != 0 {
			t.Fatalf("expected empty map, got %v", got)
		}
	})
}
