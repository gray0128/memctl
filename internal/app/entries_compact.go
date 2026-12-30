package app

import (
	"strings"

	"github.com/gray0128/memctl/internal/vault"
)

// CompactEntryDTO is the default read-time projection of MemoryEntryDTO for
// CLI (`memctl entries --json`) and MCP (`memory_entries`) queries. It omits
// provenance, audit dates, code anchors, rawLine, metadata[], and default enum
// values while preserving the entry identity, location, fact text, detail lines,
// inline links, and high-signal operational tags (`until`, non-default
// `kind: event`, and non-default `status: hypothesis`).
type CompactEntryDTO struct {
	ID           string        `json:"id"`
	FilePath     string        `json:"filePath"`
	FileRevision string        `json:"fileRevision"`
	LineNumber   int           `json:"lineNumber"`
	Heading      string        `json:"heading,omitempty"`
	FactText     string        `json:"factText"`
	DetailLines  []string      `json:"detailLines,omitempty"`
	InlineLinks  []WikiLinkDTO `json:"inlineLinks,omitempty"`
	Until        string        `json:"until,omitempty"`
	Kind         string        `json:"kind,omitempty"`
	Status       string        `json:"status,omitempty"`
}

// CompactEntryPage is the default compact entry query response shared by CLI
// `memctl entries --json` and MCP `memory_entries`. The lossless EntryPage
// contract used by Web UI `GET /api/v1/entries` and explicit `--raw` /
// `includeRaw: true` queries remains untouched.
type CompactEntryPage struct {
	Revision         string             `json:"revision"`
	Items            []CompactEntryDTO  `json:"items"`
	Total            int                `json:"total"`
	MetadataFiltered bool               `json:"metadataFiltered"`
	RelatedFiles     []RelatedFileDTO   `json:"relatedFiles,omitempty"`
	TranscriptHits   []TranscriptHitDTO `json:"transcriptHits,omitempty"`
}

// ProjectCompactEntryPage converts a lossless EntryPage into a compact
// metadata-filtered CompactEntryPage without mutating the source page.
func ProjectCompactEntryPage(page EntryPage) CompactEntryPage {
	items := make([]CompactEntryDTO, len(page.Items))
	for i, item := range page.Items {
		dto := CompactEntryDTO{
			ID:           item.ID,
			FilePath:     item.FilePath,
			FileRevision: item.FileRevision,
			LineNumber:   item.LineNumber,
			Heading:      item.Heading,
			FactText:     item.FactText,
			DetailLines:  item.DetailLines,
			InlineLinks:  item.InlineLinks,
			Until:        compactEntryUntil(item.Metadata),
		}
		if strings.EqualFold(strings.TrimSpace(item.Kind), vault.KindEvent) {
			dto.Kind = vault.KindEvent
		}
		if strings.EqualFold(strings.TrimSpace(item.Status), vault.StatusHypothesis) {
			dto.Status = vault.StatusHypothesis
		}
		items[i] = dto
	}
	return CompactEntryPage{
		Revision:         page.Revision,
		Items:            items,
		Total:            page.Total,
		MetadataFiltered: true,
		RelatedFiles:     page.RelatedFiles,
		TranscriptHits:   page.TranscriptHits,
	}
}

func compactEntryUntil(metadata []MetadataFieldDTO) string {
	until := ""
	for _, field := range metadata {
		if strings.EqualFold(strings.TrimSpace(field.Key), vault.UntilKey) {
			if value := strings.TrimSpace(field.Value); value != "" {
				until = value
			}
		}
	}
	return until
}
