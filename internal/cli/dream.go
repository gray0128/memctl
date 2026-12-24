package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/hookio"
	"github.com/gray0128/memctl/internal/memerr"
)

// runDream implements the five mutually exclusive local Dreaming modes of
// docs/04-ui-and-cli-specification.md section 1 and
// docs/12-session-corpus-dreaming.md section 2.3: --prepare, --propose,
// --list, --show and --apply. None of them writes the main repository before an
// explicit apply.
func runDream(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	show := ""
	apply := ""
	patchHash := ""
	prepare := false
	propose := false
	list := false
	includeAllFiles := false
	project := ""
	maxBytes := 0
	listLimit := 0
	agentFlag := ""
	sidFlag := ""
	for index := 0; index < len(args); index++ {
		arg := args[index]
		next := func(flag string) (string, bool) {
			if index+1 >= len(args) {
				usageError(stderr, "dream", flag+" requires a value")
				return "", false
			}
			index++
			return args[index], true
		}
		switch {
		case arg == "--show":
			value, ok := next("--show")
			if !ok {
				return ExitUsageError
			}
			show = value
		case arg == "--apply":
			value, ok := next("--apply")
			if !ok {
				return ExitUsageError
			}
			apply = value
		case arg == "--patch-hash":
			value, ok := next("--patch-hash")
			if !ok {
				return ExitUsageError
			}
			patchHash = value
		case arg == "--prepare":
			prepare = true
		case arg == "--propose":
			propose = true
		case arg == "--list":
			list = true
		case arg == "--stdin":
			// The propose input always comes from stdin; the flag exists so
			// the documented command line is explicit and a bare `--propose`
			// is not mistaken for a prompt.
		case arg == "--project":
			value, ok := next("--project")
			if !ok {
				return ExitUsageError
			}
			project = value
		case arg == "--max-bytes":
			value, ok := next("--max-bytes")
			if !ok {
				return ExitUsageError
			}
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed <= 0 {
				return usageError(stderr, "dream", "--max-bytes requires a positive integer")
			}
			maxBytes = parsed
		case arg == "--include-all-files":
			includeAllFiles = true
		case arg == "--agent":
			value, ok := next("--agent")
			if !ok {
				return ExitUsageError
			}
			agentFlag = value
		case arg == "--sid":
			value, ok := next("--sid")
			if !ok {
				return ExitUsageError
			}
			sidFlag = value
		case arg == "--limit":
			value, ok := next("--limit")
			if !ok {
				return ExitUsageError
			}
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed <= 0 {
				return usageError(stderr, "dream", "--limit requires a positive integer")
			}
			listLimit = parsed
		case arg == "--json":
			// Every mode already prints JSON; the flag documents the intent.
		default:
			return usageError(stderr, "dream", fmt.Sprintf("unknown argument %q", arg))
		}
	}

	modes := 0
	for _, value := range []string{show, apply} {
		if value != "" {
			modes++
		}
	}
	for _, value := range []bool{prepare, propose, list} {
		if value {
			modes++
		}
	}
	if modes != 1 {
		return usageError(stderr, "dream",
			"exactly one of --prepare, --propose, --list, --show or --apply is required")
	}
	if patchHash != "" && apply == "" {
		return usageError(stderr, "dream", "--patch-hash requires --apply")
	}
	if (project != "" || maxBytes != 0 || agentFlag != "" || sidFlag != "") && !prepare && !propose {
		return usageError(stderr, "dream",
			"--project, --max-bytes, --agent and --sid are only valid with --prepare or --propose")
	}
	if project != "" && propose {
		return usageError(stderr, "dream", "--project is only valid with --prepare")
	}
	if includeAllFiles && !prepare {
		return usageError(stderr, "dream", "--include-all-files is only valid with --prepare")
	}
	if listLimit != 0 && !list {
		return usageError(stderr, "dream", "--limit is only valid with --list")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "dream", err)
	}
	service := app.New(cfg)
	// Every commit an applied proposal creates records the same provenance as a
	// managed write, so the audit view never shows it as unattributed.
	service.SetCommitSource(app.CommitSource(os.Getenv))
	if cfg.BackgroundSync {
		service.EnableBackgroundSync()
	}
	ctx := context.Background()

	switch {
	case prepare:
		agent := hookio.ResolveAgent(agentFlag, os.Getenv)
		sid := hookio.NormalizeSID(hookio.ResolveSID(sidFlag, os.Getenv, hookio.Input{}), agent)
		if hookio.HasControlChar(sid) {
			return fail(stderr, "dream", memerr.New(memerr.InvalidArgument, "sid contains a control character"))
		}
		bundle, err := service.DreamPrepareLocal(ctx, dream.PrepareRequest{
			Project:         project,
			Device:          hookio.ResolveDevice(os.Getenv),
			Agent:           agent,
			SID:             sid,
			MaxBytes:        maxBytes,
			IncludeAllFiles: includeAllFiles,
		})
		if err != nil {
			return fail(stderr, "dream", err)
		}
		if err := encodeJSON(stdout, bundle); err != nil {
			return fail(stderr, "dream", err)
		}
		return ExitOK
	case propose:
		var input dream.DreamProposeInput
		decoder := json.NewDecoder(io.LimitReader(stdin, proposeInputBytes))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			return fail(stderr, "dream", fmt.Errorf("INVALID_ARGUMENT: cannot decode the proposal from stdin: %w", err))
		}
		result, err := service.DreamProposeLocal(ctx, input)
		if err != nil {
			return fail(stderr, "dream", err)
		}
		if err := encodeJSON(stdout, result); err != nil {
			return fail(stderr, "dream", err)
		}
		return ExitOK
	case list:
		proposals, err := service.DreamList(ctx, listLimit)
		if err != nil {
			return fail(stderr, "dream", err)
		}
		if proposals == nil {
			proposals = []dream.Proposal{}
		}
		if err := encodeJSON(stdout, map[string]any{"proposals": proposals}); err != nil {
			return fail(stderr, "dream", err)
		}
		return ExitOK
	case apply != "":
		if patchHash == "" {
			return usageError(stderr, "dream", "--apply requires --patch-hash HASH")
		}
		result, err := service.ApplyDream(ctx, apply, patchHash)
		if err != nil {
			return fail(stderr, "dream", err)
		}
		if err := encodeJSON(stdout, result); err != nil {
			return fail(stderr, "dream", err)
		}
		return ExitOK
	default:
		proposal, err := service.DreamProposal(ctx, show)
		if err != nil {
			return fail(stderr, "dream", err)
		}
		if err := encodeJSON(stdout, proposal); err != nil {
			return fail(stderr, "dream", err)
		}
		return ExitOK
	}
}

// proposeInputBytes bounds the structured proposal read from stdin. The
// documented request limit is 8 MiB; the proposal carries whole memory files,
// so it uses the same bound as every other JSON request.
const proposeInputBytes = 8 << 20
