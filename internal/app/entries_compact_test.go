package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectCompactEntryPage(t *testing.T) {
	uuid := "fb9061ef-4f60-4e5b-ac5c-cec50c25365f"
	page := EntryPage{
		Revision: "sha256:repo-rev",
		Total:    4,
		RelatedFiles: []RelatedFileDTO{
			{Path: "notes/other.md", Relation: "outgoing", Summary: "Other topic"},
		},
		TranscriptHits: []TranscriptHitDTO{
			{Agent: "claude-code", SessionID: "s1", TurnIndex: 0, Snippet: "checked pool", Score: 1.5},
		},
		Items: []MemoryEntryDTO{
			{
				ID:           "sha256:state-1",
				FilePath:     "notes/service.md",
				FileRevision: "sha256:file-1",
				LineNumber:   4,
				Heading:      "Decisions",
				RawLine:      "- State fact [source: agent://mac/agy/" + uuid + "; added: 2026-12-20; verified: 2026-12-28; kind: state; status: verified; anchors: pkg/a.go#Fn]",
				FactText:     "State fact",
				DetailLines:  []string{"  step 1"},
				Sources: []SourceRefDTO{{
					Raw:       "agent://mac/agy/" + uuid,
					Scheme:    "agent",
					Device:    "mac",
					Agent:     "agy",
					SessionID: uuid,
				}},
				Metadata: []MetadataFieldDTO{
					{Key: "source", Value: "agent://mac/agy/" + uuid, Raw: "source: agent://mac/agy/" + uuid},
					{Key: "added", Value: "2026-12-20", Raw: "added: 2026-12-20"},
					{Key: "verified", Value: "2026-12-28", Raw: "verified: 2026-12-28"},
					{Key: "kind", Value: "state", Raw: "kind: state"},
					{Key: "status", Value: "verified", Raw: "status: verified"},
					{Key: "anchors", Value: "pkg/a.go#Fn", Raw: "anchors: pkg/a.go#Fn"},
				},
				AddedDate:    "2026-12-20",
				VerifiedDate: "2026-12-28",
				Kind:         "state",
				Status:       "verified",
				Anchors:      []string{"pkg/a.go#Fn"},
				InlineLinks: []WikiLinkDTO{{
					SourceFile:   "notes/service.md",
					LineNumber:   4,
					RawTarget:    "notes/other",
					Exists:       true,
					ResolvedPath: "notes/other.md",
				}},
			},
			{
				ID:           "sha256:proc-2",
				FilePath:     "notes/service.md",
				FileRevision: "sha256:file-1",
				LineNumber:   6,
				FactText:     "Procedural recipe",
				Kind:         "procedural",
				Status:       "verified",
				Metadata: []MetadataFieldDTO{
					{Key: "until", Value: " 2027-03-15 ", Raw: "until: 2027-03-15"},
				},
			},
			{
				ID:           "sha256:event-3",
				FilePath:     "notes/service.md",
				FileRevision: "sha256:file-1",
				LineNumber:   8,
				FactText:     "Sealed release v2.0",
				Kind:         "EVENT",
				Status:       "HYPOTHESIS",
				Metadata: []MetadataFieldDTO{
					{Key: "Until", Value: "2027-06-01", Raw: "Until: 2027-06-01"},
				},
			},
		},
	}

	compact := ProjectCompactEntryPage(page)
	if !compact.MetadataFiltered {
		t.Fatal("expected MetadataFiltered=true")
	}
	if compact.Revision != page.Revision || compact.Total != page.Total {
		t.Fatalf("page metadata mismatch: %+v", compact)
	}
	if len(compact.RelatedFiles) != 1 || len(compact.TranscriptHits) != 1 {
		t.Fatalf("lost relatedFiles or transcriptHits: %+v", compact)
	}
	if len(compact.Items) != 3 {
		t.Fatalf("got %d items, want 3", len(compact.Items))
	}

	// Item 0: default state/verified omitted, details & inlineLinks kept.
	if compact.Items[0].Kind != "" || compact.Items[0].Status != "" || compact.Items[0].Until != "" {
		t.Fatalf("item 0 leaked default kind/status/until: %+v", compact.Items[0])
	}
	if compact.Items[0].ID != "sha256:state-1" || compact.Items[0].FileRevision != "sha256:file-1" ||
		compact.Items[0].Heading != "Decisions" || len(compact.Items[0].DetailLines) != 1 || len(compact.Items[0].InlineLinks) != 1 {
		t.Fatalf("item 0 lost expected fields: %+v", compact.Items[0])
	}

	// Item 1: procedural omitted, trimmed until kept.
	if compact.Items[1].Kind != "" || compact.Items[1].Status != "" || compact.Items[1].Until != "2027-03-15" {
		t.Fatalf("item 1 unexpected projection: %+v", compact.Items[1])
	}

	// Item 2: non-default event & hypothesis normalized and preserved with until.
	if compact.Items[2].Kind != "event" || compact.Items[2].Status != "hypothesis" || compact.Items[2].Until != "2027-06-01" {
		t.Fatalf("item 2 unexpected projection: %+v", compact.Items[2])
	}

	rawJSON, err := json.Marshal(compact)
	if err != nil {
		t.Fatalf("marshal compact page: %v", err)
	}
	encoded := string(rawJSON)
	if strings.Contains(encoded, uuid) {
		t.Fatalf("compact JSON leaked source UUID: %s", encoded)
	}
	for _, forbiddenKey := range []string{`"rawLine"`, `"metadata"`, `"sources"`, `"addedDate"`, `"verifiedDate"`, `"anchors"`} {
		if strings.Contains(encoded, forbiddenKey) {
			t.Fatalf("compact JSON leaked forbidden key %s: %s", forbiddenKey, encoded)
		}
	}
	if !strings.Contains(encoded, `"metadataFiltered":true`) {
		t.Fatalf("compact JSON missing metadataFiltered:true: %s", encoded)
	}

	// Empty page serializes items as [] rather than null.
	empty := ProjectCompactEntryPage(EntryPage{Revision: "sha256:empty"})
	emptyJSON, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty compact page: %v", err)
	}
	if !strings.Contains(string(emptyJSON), `"items":[]`) || !strings.Contains(string(emptyJSON), `"metadataFiltered":true`) {
		t.Fatalf("unexpected empty compact JSON: %s", emptyJSON)
	}
}
