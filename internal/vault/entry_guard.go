package vault

import (
	"fmt"

	"github.com/gray0128/memctl/internal/memerr"
)

// Fact length bounds from docs/21-curation-primitives-and-archive-tier-plan.md
// section 2.1.2 (OD-01). Read and parse stay lossless for historical oversized
// lines; these limits apply only when new or rewritten facts are submitted.
const (
	MaxRecommendedFactBytes = 600
	MaxEventFactBytes       = 600
	MaxFactBytes            = 1200
)

// CheckFactLength checks a single-line fact against the write-time byte limits
// for kind. An empty kind is treated like a non-event entry.
func CheckFactLength(factText, kind string) (warning string, err error) {
	n := len(factText)
	if kind == KindEvent {
		if n > MaxEventFactBytes {
			return "", memerr.New(memerr.LimitExceeded,
				"event fact is %d bytes (exceeds %d B limit for kind: event); keep milestone facts concise and move details into associated state/procedural entries or repo docs",
				n, MaxEventFactBytes)
		}
		return "", nil
	}
	if n > MaxFactBytes {
		return "", memerr.New(memerr.LimitExceeded,
			"fact is %d bytes (exceeds %d B limit); distill the top-level conclusion and move multi-step commands or details into detailLines",
			n, MaxFactBytes)
	}
	if n > MaxRecommendedFactBytes {
		return fmt.Sprintf("fact is %d bytes (> %d B recommended); move multi-step commands or details into detailLines",
			n, MaxRecommendedFactBytes), nil
	}
	return "", nil
}
