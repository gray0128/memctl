package doctor_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/doctor"
)

func TestTopicBloatArchiveTierThresholds(t *testing.T) {
	dir := newDoctorRepo(t)
	writeRepoFile(t, dir, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/svc]]\n")
	writeRepoFile(t, dir, "notes/svc.md", "# Svc\n"+
		"历史归档：[[notes/archive-ok]]\n"+
		"历史归档：[[notes/archive-wide]]\n"+
		"历史归档：[[notes/archive-long]]\n")

	// 30 KiB archive is below 48 KiB limit: no TOPIC_BLOAT.
	writeRepoFile(t, dir, "notes/archive-ok.md", "# Archive OK\n\n"+strings.Repeat("a", 30*1024)+"\n")
	// Over 48 KiB archive triggers TOPIC_BLOAT with archive limits in message.
	writeRepoFile(t, dir, "notes/archive-wide.md", "# Archive Wide\n\n"+strings.Repeat("b", doctor.MaxArchiveTopicBytes)+"\n")
	// Over 400 lines archive triggers TOPIC_BLOAT with archive limits in message.
	var long strings.Builder
	for i := 0; i < doctor.MaxArchiveTopicLines+1; i++ {
		fmt.Fprintf(&long, "line %d\n", i)
	}
	writeRepoFile(t, dir, "notes/archive-long.md", long.String())

	report := checkT144(t, dir)
	issues := issuesWithCode(report, doctor.CodeTopicBloat)
	if len(issues) != 2 {
		t.Fatalf("TOPIC_BLOAT issues = %+v, want 2 (archive-long and archive-wide)", issues)
	}
	wantFiles := map[string]bool{"notes/archive-wide.md": false, "notes/archive-long.md": false}
	for _, iss := range issues {
		if _, ok := wantFiles[iss.FilePath]; !ok {
			t.Fatalf("unexpected TOPIC_BLOAT file %s: %+v", iss.FilePath, iss)
		}
		wantFiles[iss.FilePath] = true
		if !strings.Contains(iss.Message, fmt.Sprintf("%d line", doctor.MaxArchiveTopicLines)) ||
			!strings.Contains(iss.Message, fmt.Sprintf("%d byte", doctor.MaxArchiveTopicBytes)) {
			t.Fatalf("archive TOPIC_BLOAT message missing archive limits: %q", iss.Message)
		}
	}

	if doctor.TopicBloat("notes/archive-svc-p1.md", 300, 30*1024) {
		t.Fatal("300-line / 30 KiB archive must not trigger TopicBloat")
	}
	if !doctor.TopicBloat("notes/svc.md", 300, 30*1024) {
		t.Fatal("300-line / 30 KiB active topic must trigger TopicBloat")
	}
}
