package corpus

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gray0128/memctl/internal/memerr"
)

// PruneOptions selects which unconsumed session digests PruneFiltered removes
// from the local corpus cache. At least one filter flag or positive OlderThan
// duration must be specified to prevent accidental bare wipes.
type PruneOptions struct {
	OlderThan    time.Duration
	WroteMemory  bool
	EmptyProject bool
	LowSignal    bool
	All          bool
	DryRun       bool
}

// PruneResult summarizes a PruneFiltered run.
type PruneResult struct {
	Scanned    int      `json:"scanned"`
	Matched    int      `json:"matched"`
	Removed    int      `json:"removed"`
	DryRun     bool     `json:"dryRun"`
	RemovedIDs []string `json:"removedIds,omitempty"`
}

// PruneFiltered deterministically removes unconsumed digests matching opts from
// the local cache while preserving consumed audit tombstones (`ConsumedBy != ""`)
// until normal TTL expiry.
//
// Filter semantics:
//   - Safety guard: if OlderThan <= 0 and no boolean filter is set, returns INVALID_ARGUMENT.
//   - Category match: if All is true, all unconsumed digests match; else if any of
//     WroteMemory, EmptyProject, or LowSignal is true, the union of selected categories
//     matches; else (only OlderThan > 0) all categories match.
//   - Age filter: if OlderThan > 0, matched digests must ALSO satisfy
//     now.Sub(digestTime) >= OlderThan (AND with category match).
//   - DryRun: computes Scanned, Matched, and RemovedIDs without deleting files.
func (c *Cache) PruneFiltered(now time.Time, opts PruneOptions) (PruneResult, error) {
	res := PruneResult{DryRun: opts.DryRun}
	if opts.OlderThan < 0 {
		return res, memerr.New(memerr.InvalidArgument, "olderThan duration must not be negative")
	}
	if opts.OlderThan == 0 && !opts.WroteMemory && !opts.EmptyProject && !opts.LowSignal && !opts.All {
		return res, memerr.New(memerr.InvalidArgument,
			"prune requires at least one filter (older-than, wrote-memory, empty-project, low-signal, or all)")
	}
	if c == nil {
		return res, nil
	}

	entries, err := os.ReadDir(c.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return res, nil
		}
		return res, memerr.Wrap(memerr.IOFailed, err, "cannot list corpus cache %s", c.dir)
	}

	hasCategory := opts.WroteMemory || opts.EmptyProject || opts.LowSignal
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || entry.Name() == projectsFileName {
			continue
		}
		path := filepath.Join(c.dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		digest, err := decodeDigest(data)
		if err != nil {
			continue
		}
		res.Scanned++

		// Preserve consumed audit tombstones until normal TTL expiry.
		if digest.ConsumedBy != "" {
			continue
		}

		if !matchesPruneCategory(digest, opts, hasCategory) {
			continue
		}

		if opts.OlderThan > 0 {
			ts := digestTimestamp(digest, entry)
			if ts.IsZero() || now.Sub(ts) < opts.OlderThan {
				continue
			}
		}

		res.Matched++
		id := digest.Agent + "/" + digest.SessionID
		if opts.DryRun {
			res.RemovedIDs = append(res.RemovedIDs, id)
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return res, memerr.Wrap(memerr.IOFailed, err, "cannot remove corpus digest %s", entry.Name())
		}
		res.Removed++
		res.RemovedIDs = append(res.RemovedIDs, id)
	}
	sort.Strings(res.RemovedIDs)
	return res, nil
}

func matchesPruneCategory(d Digest, opts PruneOptions, hasCategory bool) bool {
	if opts.All || !hasCategory {
		return true
	}
	if opts.WroteMemory && d.WroteMemoryInSess {
		return true
	}
	if opts.EmptyProject && (strings.TrimSpace(d.CwdBase) == "" || strings.TrimSpace(d.CwdKey) == "") {
		return true
	}
	if opts.LowSignal && isLowSignalDigest(d) {
		return true
	}
	return false
}

// isLowSignalDigest reports whether an unconsumed digest is a <= 1 turn,
// zero-tool, zero-outcome session that did not write memory.
func isLowSignalDigest(d Digest) bool {
	if d.WroteMemoryInSess || len(d.Turns) > 1 {
		return false
	}
	if len(d.Turns) == 0 {
		return true
	}
	return len(d.Turns[0].Tools) == 0 && len(d.Turns[0].ToolOutcomes) == 0
}

func digestTimestamp(d Digest, entry fs.DirEntry) time.Time {
	if d.UpdatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, d.UpdatedAt); err == nil {
			return parsed
		}
	}
	if d.SourceMtime != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, d.SourceMtime); err == nil {
			return parsed
		}
	}
	if info, err := entry.Info(); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}
