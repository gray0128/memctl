package syncer

import (
	"strings"
	"testing"
)

func TestTryAutoMergeAppend(t *testing.T) {
	t.Run("concurrent EOF append in same section", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n"
		onto := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n- fact remote [source: agent://mac/agy/2; added: 2026-12-11]\n"
		replayed := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n- fact local [source: agent://nuc/bot/3; added: 2026-12-11]\n"

		merged, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected auto-merge to succeed")
		}
		if !strings.Contains(merged, "fact remote") || !strings.Contains(merged, "fact local") {
			t.Fatalf("merged content missing facts:\n%s", merged)
		}
		if strings.Index(merged, "fact remote") > strings.Index(merged, "fact local") {
			t.Fatalf("expected onto fact before replayed fact:\n%s", merged)
		}
	})

	t.Run("local creates new heading while remote appends", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n"
		onto := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n- fact remote [source: agent://mac/agy/2; added: 2026-12-11]\n"
		replayed := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n\n## Nodes & Agents\n\n- fact local [source: agent://nuc/bot/3; added: 2026-12-11]\n"

		merged, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected auto-merge to succeed")
		}
		if !strings.Contains(merged, "fact remote") || !strings.Contains(merged, "## Nodes & Agents\n\n- fact local") {
			t.Fatalf("unexpected merged content:\n%s", merged)
		}
	})

	t.Run("both sides create same new heading", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n"
		onto := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n\n## Nodes & Agents\n\n- fact remote [source: agent://mac/agy/2; added: 2026-12-11]\n"
		replayed := "# Topic\n\n## Decisions\n\n- fact 0 [source: agent://a/x/1; added: 2026-12-10]\n\n## Nodes & Agents\n\n- fact local [source: agent://nuc/bot/3; added: 2026-12-11]\n"

		merged, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected auto-merge to succeed")
		}
		if count := strings.Count(merged, "## Nodes & Agents"); count != 1 {
			t.Fatalf("expected 1 heading, got %d:\n%s", count, merged)
		}
		if !strings.Contains(merged, "fact remote") || !strings.Contains(merged, "fact local") {
			t.Fatalf("merged content missing facts:\n%s", merged)
		}
	})

	t.Run("MEMORY.md Index concurrent append preserves Working preferences and dedups link", func(t *testing.T) {
		base := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n\n## Working preferences\n\n- pref 1 [source: agent://a/x/1; added: 2026-12-10]\n"
		onto := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n- [[notes/b]] — beta remote\n\n## Working preferences\n\n- pref 1 [source: agent://a/x/1; added: 2026-12-10]\n"
		replayed := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n- [[notes/c]] — gamma local\n\n## Working preferences\n\n- pref 1 [source: agent://a/x/1; added: 2026-12-10]\n"

		merged, ok := tryAutoMergeAppend("MEMORY.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected auto-merge to succeed")
		}
		if !strings.Contains(merged, "- [[notes/b]] — beta remote") || !strings.Contains(merged, "- [[notes/c]] — gamma local") {
			t.Fatalf("merged MEMORY.md missing links:\n%s", merged)
		}
		if strings.Index(merged, "[[notes/c]]") > strings.Index(merged, "## Working preferences") {
			t.Fatalf("Index link inserted after Working preferences:\n%s", merged)
		}

		// Same link with different summary is deduplicated
		replayedDup := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n- [[notes/b]] — beta local different summary\n\n## Working preferences\n\n- pref 1 [source: agent://a/x/1; added: 2026-12-10]\n"
		mergedDup, ok := tryAutoMergeAppend("MEMORY.md", base, onto, replayedDup)
		if !ok {
			t.Fatal("expected auto-merge dedup to succeed")
		}
		if mergedDup != onto {
			t.Fatalf("expected duplicate Index link to keep onto unchanged, got:\n%s", mergedDup)
		}
	})

	t.Run("identical duplicate bullet keeps onto unchanged", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0\n"
		line := "- same fact [source: agent://mac/agy/2; added: 2026-12-11]\n"
		onto := base + line
		replayed := base + line

		merged, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected duplicate auto-merge to succeed")
		}
		if merged != onto {
			t.Fatalf("expected merged == onto, got:\n%s", merged)
		}
	})

	t.Run("refuses when onto deleted target heading", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0\n"
		onto := "# Topic\n\n## Renamed\n\n- fact 0\n- fact remote\n"
		replayed := "# Topic\n\n## Decisions\n\n- fact 0\n- fact local\n"

		if _, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed); ok {
			t.Fatal("expected refusal when onto deleted/renamed section heading")
		}
	})

	t.Run("refuses when replayed edited or deleted existing line", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0\n- fact 1\n"
		onto := "# Topic\n\n## Decisions\n\n- fact 0\n- fact 1\n- fact remote\n"
		replayed := "# Topic\n\n## Decisions\n\n- fact 0 edited\n- fact 1\n- fact local\n"

		if _, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed); ok {
			t.Fatal("expected refusal when replayed modified an existing line")
		}
	})

	t.Run("refuses non-bullet prose additions", func(t *testing.T) {
		base := "# Topic\n\n## Decisions\n\n- fact 0\n"
		onto := base + "- fact remote\n"
		replayed := base + "Plain paragraph line\n"

		if _, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed); ok {
			t.Fatal("expected refusal for non-bullet paragraph")
		}
	})

	t.Run("concurrent multi-line bullet blocks with detailLines", func(t *testing.T) {
		base := "# Topic\n\n## Recipes\n\n- base recipe [source: agent://a/x/1; added: 2026-12-10]\n"
		onto := base +
			"- remote recipe [source: agent://mac/agy/2; added: 2026-12-11]\n" +
			"  step remote 1\n" +
			"  step remote 2\n"
		replayed := base +
			"- local recipe [source: agent://nuc/bot/3; added: 2026-12-11]\n" +
			"  step local 1\n" +
			"\tstep local 2\n"

		merged, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected multi-line auto-merge to succeed")
		}
		wantRemote := "- remote recipe [source: agent://mac/agy/2; added: 2026-12-11]\n  step remote 1\n  step remote 2\n"
		wantLocal := "- local recipe [source: agent://nuc/bot/3; added: 2026-12-11]\n  step local 1\n\tstep local 2\n"
		if !strings.Contains(merged, wantRemote) || !strings.Contains(merged, wantLocal) {
			t.Fatalf("merged content lost detail lines:\n%s", merged)
		}
		if strings.Index(merged, wantRemote) > strings.Index(merged, wantLocal) {
			t.Fatalf("expected remote block before local block:\n%s", merged)
		}
	})

	t.Run("deduplicates identical multi-line block", func(t *testing.T) {
		base := "# Topic\n\n## Recipes\n\n- base recipe\n"
		block := "- same recipe [source: agent://mac/agy/2; added: 2026-12-11]\n  step 1\n  step 2\n"
		onto := base + block
		replayed := base + block

		merged, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected duplicate multi-line auto-merge to succeed")
		}
		if merged != onto {
			t.Fatalf("expected merged == onto, got:\n%s", merged)
		}
	})

	t.Run("refuses dangling indented detail line without bullet", func(t *testing.T) {
		base := "# Topic\n\n## Recipes\n\n- base recipe\n"
		onto := base + "- remote recipe\n"
		replayed := base + "\n  orphan detail line\n"

		if _, ok := tryAutoMergeAppend("notes/topic.md", base, onto, replayed); ok {
			t.Fatal("expected refusal for dangling indented line")
		}
	})

	t.Run("multi-line bullet in MEMORY.md skips ontoIndexHasLink", func(t *testing.T) {
		base := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n"
		onto := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n- [[notes/b]] — beta\n"
		replayed := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n- [[notes/b]] — detail entry\n  extra note\n"

		merged, ok := tryAutoMergeAppend("MEMORY.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected auto-merge to succeed")
		}
		if !strings.Contains(merged, "  extra note\n") {
			t.Fatalf("expected multi-line block not to be dropped by ontoIndexHasLink:\n%s", merged)
		}
	})

	t.Run("non-index bullet referencing indexed link is not dropped", func(t *testing.T) {
		base := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n\n## Working preferences\n\n- keep rules crisp\n"
		onto := "# Memory\n\n## Index\n\n- [[notes/a]] — alpha\n- [[notes/b]] — beta\n\n## Working preferences\n\n- keep rules crisp\n"
		replayed := base + "- Always follow [[notes/b]] timeout rules\n"

		merged, ok := tryAutoMergeAppend("MEMORY.md", base, onto, replayed)
		if !ok {
			t.Fatal("expected auto-merge to succeed")
		}
		if !strings.Contains(merged, "- Always follow [[notes/b]] timeout rules\n") {
			t.Fatalf("expected non-index preference bullet to be preserved:\n%s", merged)
		}
	})
}
