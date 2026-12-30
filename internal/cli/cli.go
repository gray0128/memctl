package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/hookio"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

const (
	ExitOK         = 0
	ExitError      = 1
	ExitUsageError = 2
)

// Run executes the CLI command and returns an exit code per docs/04-ui-and-cli-specification.md.
// version and help never access the memory repository, state directory, Git, or Node.js.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	lang, args, err := resolveHelpLanguage(os.Getenv, args)
	if err != nil {
		fmt.Fprintf(stderr, "memctl: %v\n", err)
		fmt.Fprintln(stderr, `Run "memctl help" for usage.`)
		return ExitUsageError
	}

	if len(args) == 0 {
		fmt.Fprintln(stderr, "memctl: missing subcommand")
		fmt.Fprint(stderr, renderRootHelp(lang))
		return ExitUsageError
	}

	sub := args[0]
	rest := args[1:]

	// Help is available without touching the repository. `help` and the
	// top-level flags open the overview; `<command> --help` opens that command
	// page. A --help after `--` belongs to a wrapped command.
	if sub == "help" || sub == "--help" || sub == "-h" {
		return runHelp(rest, lang, stdout, stderr)
	}
	if command, known := lookupHelpCommand(sub); known {
		if wantsHelp, wantsJSON := helpRequest(rest); wantsHelp {
			return printCommandHelp(command, lang, wantsJSON, stdout, stderr)
		}
	}

	switch sub {
	case "version", "--version", "-v":
		if len(rest) > 0 {
			return usageError(stderr, "version", fmt.Sprintf("unexpected arguments: %s", strings.Join(rest, " ")))
		}
		v := strings.TrimSpace(version)
		if v == "" {
			v = "v2.0.0-dev"
		}
		fmt.Fprintf(stdout, "memctl %s\n", v)
		return ExitOK

	case "init":
		return runInit(rest, stdout, stderr)

	case "read":
		return runRead(rest, stdout, stderr)

	case "add":
		return runAdd(rest, stdout, stderr)

	case "replace":
		return runReplace(rest, stdout, stderr)

	case "rm":
		return runRm(rest, stdout, stderr)

	case "write":
		return runWrite(rest, stdin, stdout, stderr)

	case "sync":
		return runSync(rest, stdin, stdout, stderr)

	case "end":
		return runEnd(rest, stdin, stdout, stderr)

	case "start":
		return runStart(rest, stdin, stdout, stderr)

	case "context":
		return runContext(rest, stdin, stdout, stderr)

	case "pull":
		return runPull(rest, stdin, stdout, stderr)

	case "tag":
		return runTag(rest, stdout, stderr)

	case "wrap":
		return runWrap(rest, stdin, stdout, stderr)

	case "resolve":
		return runResolve(rest, stdout, stderr)

	case "recover":
		return runRecover(rest, stdout, stderr)

	case "doctor":
		return runDoctor(rest, stdout, stderr)

	case "entries":
		return runEntries(rest, stdout, stderr)

	case "dream":
		return runDream(rest, stdin, stdout, stderr)

	case "install":
		return runInstall(rest, stdout, stderr)

	case "dsh":
		return runDsh(rest, stdout, stderr)

	case "pi":
		return runPi(rest, stdout, stderr)

	case "update":
		return runUpdate(rest, stdout, stderr, version)

	case "ui":
		return runUI(rest, stdout, stderr)

	case "mcp":
		return runMCP(rest, stdin, stdout, stderr, version)
	}

	if strings.HasPrefix(sub, "-") {
		fmt.Fprintf(stderr, "memctl: unknown flag %q\n", sub)
		fmt.Fprint(stderr, renderRootHelp(lang))
		return ExitUsageError
	}

	fmt.Fprintf(stderr, "memctl: unknown command %q\n", sub)
	fmt.Fprint(stderr, renderRootHelp(lang))
	return ExitUsageError
}

// runInit implements `init [remote-url] --confirm-private`. Without a URL it
// creates or reuses a local-only repository. With a URL it connects to an
// empty remote, clones a remote with history, or attaches a remote to an
// existing local repository.
func runInit(args []string, stdout, stderr io.Writer) int {
	remoteURL := ""
	confirmPrivate := false
	for _, arg := range args {
		switch {
		case arg == "--confirm-private":
			confirmPrivate = true
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "init", fmt.Sprintf("unknown flag %q", arg))
		case remoteURL == "":
			remoteURL = arg
		default:
			return usageError(stderr, "init", fmt.Sprintf("unexpected argument %q", arg))
		}
	}
	if remoteURL != "" && !confirmPrivate {
		return usageError(stderr, "init", "connecting a remote requires --confirm-private to confirm the remote is private and owned by you")
	}
	if remoteURL == "" && confirmPrivate {
		return usageError(stderr, "init", "--confirm-private requires a remote URL")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "init", err)
	}
	service := app.New(cfg)
	service.SetCommitSource(app.CommitSource(os.Getenv))
	result, err := service.Init(context.Background(), app.InitOptions{
		RemoteURL:      remoteURL,
		ConfirmPrivate: confirmPrivate,
		Interactive:    hasTerminal(),
	})
	printInitResult(stdout, result)
	if err != nil {
		return fail(stderr, "init", err)
	}
	return ExitOK
}

func printInitResult(stdout io.Writer, result app.InitResult) {
	if result.RepoPath == "" {
		return
	}
	fmt.Fprintf(stdout, "memory repo: %s\nstate: %s\n", result.RepoPath, result.State)
	if result.Head != "" {
		fmt.Fprintf(stdout, "head: %s\n", result.Head)
	}
	if result.RemoteState != "" {
		fmt.Fprintf(stdout, "remote: %s\n", result.RemoteState)
	}
}

// runRead implements `read <path> [--json] [--raw | --include-raw]`.
func runRead(args []string, stdout, stderr io.Writer) int {
	relPath := ""
	asJSON := false
	includeRaw := false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case arg == "--raw" || arg == "--include-raw":
			includeRaw = true
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "read", fmt.Sprintf("unknown flag %q", arg))
		case relPath == "":
			relPath = arg
		default:
			return usageError(stderr, "read", fmt.Sprintf("unexpected argument %q", arg))
		}
	}
	if relPath == "" {
		return usageError(stderr, "read", "missing required <path> argument")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "read", err)
	}
	ctx := app.WithTelemetryContext(context.Background(), "cli", hookio.NormalizeSID(hookio.ResolveSID("", os.Getenv, hookio.Input{}), hookio.ResolveAgent("", os.Getenv)))
	file, err := app.New(cfg).ReadFile(ctx, relPath)
	if err != nil {
		return fail(stderr, "read", err)
	}

	if !includeRaw {
		isMarkdown := vault.IsMarkdownPath(file.RelPath)
		content := file.RawContent
		if isMarkdown {
			content = vault.StripFileInjectionMetadata(content, false)
		}
		if !asJSON {
			fmt.Fprint(stdout, content)
			return ExitOK
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		payload := struct {
			FilePath         string              `json:"filePath"`
			Content          string              `json:"content"`
			MetadataFiltered bool                `json:"metadataFiltered"`
			HiddenExpired    int                 `json:"hiddenExpired,omitempty"`
			RelatedFiles     []vault.RelatedFile `json:"relatedFiles,omitempty"`
		}{
			FilePath:         file.RelPath,
			Content:          content,
			MetadataFiltered: isMarkdown,
			HiddenExpired:    file.HiddenExpired,
			RelatedFiles:     file.RelatedFiles,
		}
		if err := encoder.Encode(payload); err != nil {
			return fail(stderr, "read", memerr.Wrap(memerr.IOFailed, err, "cannot write JSON output"))
		}
		return ExitOK
	}

	if !asJSON {
		fmt.Fprint(stdout, file.RawContent)
		return ExitOK
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	payload := struct {
		FilePath      string              `json:"filePath"`
		FileRevision  string              `json:"fileRevision"`
		RawContent    string              `json:"rawContent"`
		HiddenExpired int                 `json:"hiddenExpired,omitempty"`
		RelatedFiles  []vault.RelatedFile `json:"relatedFiles,omitempty"`
	}{
		FilePath:      file.RelPath,
		FileRevision:  file.FileRevision,
		RawContent:    file.RawContent,
		HiddenExpired: file.HiddenExpired,
		RelatedFiles:  file.RelatedFiles,
	}
	if err := encoder.Encode(payload); err != nil {
		return fail(stderr, "read", memerr.Wrap(memerr.IOFailed, err, "cannot write JSON output"))
	}
	return ExitOK
}

// runWrite implements `write <path> --base REV --stdin [--agent NAME] [--sid ID]
// [--force-delete-event]`. stdin is the file's new text, not Hook JSON.
func runWrite(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	relPath := ""
	base := ""
	baseSet := false
	useStdin := false
	agent := ""
	sid := ""
	forceDeleteEvent := false

	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--stdin":
			useStdin = true
		case arg == "--force-delete-event":
			forceDeleteEvent = true
		case arg == "--base" || arg == "--agent" || arg == "--sid":
			if index+1 >= len(args) {
				return usageError(stderr, "write", arg+" requires a value")
			}
			index++
			value := args[index]
			switch arg {
			case "--base":
				base, baseSet = value, true
			case "--agent":
				agent = value
			case "--sid":
				sid = value
			}
		case strings.HasPrefix(arg, "--base="):
			base, baseSet = strings.TrimPrefix(arg, "--base="), true
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "--sid="):
			sid = strings.TrimPrefix(arg, "--sid=")
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "write", fmt.Sprintf("unknown flag %q", arg))
		case relPath == "":
			relPath = arg
		default:
			return usageError(stderr, "write", fmt.Sprintf("unexpected argument %q", arg))
		}
	}

	if relPath == "" {
		return usageError(stderr, "write", "missing required <path> argument")
	}
	if !baseSet {
		return usageError(stderr, "write", "missing required --base revision (a fileRevision or absent)")
	}
	if !useStdin {
		return usageError(stderr, "write", "missing required --stdin flag")
	}

	content, err := readLimited(stdin, vault.MaxTextFileBytes)
	if err != nil {
		return fail(stderr, "write", err)
	}
	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "write", err)
	}
	service := app.New(cfg)
	if cfg.BackgroundSync {
		service.EnableBackgroundSync()
	}
	resolvedAgent := hookio.ResolveAgent(agent, os.Getenv)
	resolvedSID, sidOrigin := hookio.ResolveSIDWithOrigin(sid, os.Getenv, hookio.Input{})
	resolvedSID = hookio.NormalizeSID(resolvedSID, resolvedAgent)
	if hookio.HasControlChar(resolvedSID) {
		return fail(stderr, "write", memerr.New(memerr.InvalidArgument, "sid contains a control character"))
	}
	result, err := service.Apply(context.Background(), app.MutationRequest{
		Changes: []app.FileChange{{
			Path:             relPath,
			ExpectedRevision: base,
			Action:           app.ActionPut,
			RawContent:       string(content),
		}},
		Agent:            resolvedAgent,
		SessionID:        resolvedSID,
		SessionOrigin:    sidOrigin,
		Device:           hookio.ResolveDevice(os.Getenv),
		ForceDeleteEvent: forceDeleteEvent,
	})
	if err != nil {
		return fail(stderr, "write", err)
	}
	fmt.Fprintf(stdout, "transaction: %s\ncommit: %s\nrevision: %s\nsync: %s\n",
		result.TransactionID, result.Commit, result.Revision, result.SyncState)
	return ExitOK
}

// runAdd implements `add <path> --fact TEXT [--detail LINE ...] [--heading TEXT]
// [--until YYYY-MM-DD] [--kind state|event|procedural] [--status verified|hypothesis]
// [--anchors LIST] [--index-summary TEXT] [--project NAME] [--agent NAME] [--sid ID] [--json]`.
func runAdd(args []string, stdout, stderr io.Writer) int {
	var relPath string
	var fact string
	factSet := false
	var detailLines []string
	var heading string
	var until string
	var kind string
	var status string
	var anchorsRaw string
	anchorsSet := false
	var indexSummary string
	var project string
	var agent string
	var sid string
	jsonMode := false

	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--json":
			jsonMode = true
		case arg == "--fact" || arg == "--detail" || arg == "--heading" || arg == "--until" || arg == "--kind" || arg == "--status" || arg == "--anchors" || arg == "--index-summary" || arg == "--project" || arg == "--agent" || arg == "--sid":
			if index+1 >= len(args) {
				return usageError(stderr, "add", arg+" requires a value")
			}
			index++
			switch arg {
			case "--fact":
				fact, factSet = args[index], true
			case "--detail":
				detailLines = append(detailLines, args[index])
			case "--heading":
				heading = args[index]
			case "--until":
				until = args[index]
			case "--kind":
				kind = args[index]
			case "--status":
				status = args[index]
			case "--anchors":
				anchorsRaw, anchorsSet = args[index], true
			case "--index-summary":
				indexSummary = args[index]
			case "--project":
				project = args[index]
			case "--agent":
				agent = args[index]
			case "--sid":
				sid = args[index]
			}
		case strings.HasPrefix(arg, "--fact="):
			fact, factSet = strings.TrimPrefix(arg, "--fact="), true
		case strings.HasPrefix(arg, "--detail="):
			detailLines = append(detailLines, strings.TrimPrefix(arg, "--detail="))
		case strings.HasPrefix(arg, "--heading="):
			heading = strings.TrimPrefix(arg, "--heading=")
		case strings.HasPrefix(arg, "--until="):
			until = strings.TrimPrefix(arg, "--until=")
		case strings.HasPrefix(arg, "--kind="):
			kind = strings.TrimPrefix(arg, "--kind=")
		case strings.HasPrefix(arg, "--status="):
			status = strings.TrimPrefix(arg, "--status=")
		case strings.HasPrefix(arg, "--anchors="):
			anchorsRaw, anchorsSet = strings.TrimPrefix(arg, "--anchors="), true
		case strings.HasPrefix(arg, "--index-summary="):
			indexSummary = strings.TrimPrefix(arg, "--index-summary=")
		case strings.HasPrefix(arg, "--project="):
			project = strings.TrimPrefix(arg, "--project=")
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "--sid="):
			sid = strings.TrimPrefix(arg, "--sid=")
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "add", fmt.Sprintf("unknown flag %q", arg))
		case relPath == "":
			relPath = arg
		default:
			return usageError(stderr, "add", fmt.Sprintf("unexpected argument %q", arg))
		}
	}

	if relPath == "" {
		return usageError(stderr, "add", "missing required <path> argument")
	}
	if !factSet || strings.TrimSpace(fact) == "" {
		return usageError(stderr, "add", "missing required --fact text")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "add", err)
	}
	service := app.New(cfg)
	if cfg.BackgroundSync {
		service.EnableBackgroundSync()
	}
	var anchors []string
	if anchorsSet {
		for _, part := range strings.Split(anchorsRaw, ",") {
			anchors = append(anchors, strings.TrimSpace(part))
		}
	}
	resolvedAgent := hookio.ResolveAgent(agent, os.Getenv)
	resolvedSID, sidOrigin := hookio.ResolveSIDWithOrigin(sid, os.Getenv, hookio.Input{})
	resolvedSID = hookio.NormalizeSID(resolvedSID, resolvedAgent)
	if hookio.HasControlChar(resolvedSID) {
		return fail(stderr, "add", memerr.New(memerr.InvalidArgument, "sid contains a control character"))
	}
	result, err := service.AppendEntry(context.Background(), app.AppendEntryRequest{
		FilePath:      relPath,
		Heading:       heading,
		FactText:      fact,
		DetailLines:   detailLines,
		Until:         until,
		Kind:          kind,
		Status:        status,
		Anchors:       anchors,
		IndexSummary:  indexSummary,
		Project:       project,
		Agent:         resolvedAgent,
		SessionID:     resolvedSID,
		SessionOrigin: sidOrigin,
		Device:        hookio.ResolveDevice(os.Getenv),
	})
	if err != nil {
		return fail(stderr, "add", err)
	}

	if jsonMode {
		payload := struct {
			Transaction        string                     `json:"transaction"`
			Commit             string                     `json:"commit"`
			Revision           string                     `json:"revision"`
			Sync               string                     `json:"sync"`
			IndexUpdated       bool                       `json:"indexUpdated"`
			Entry              app.MemoryEntryDTO         `json:"entry"`
			Warnings           []string                   `json:"warnings,omitempty"`
			ConflictCandidates []app.ConflictCandidateDTO `json:"conflictCandidates,omitempty"`
		}{
			Transaction:        result.Result.TransactionID,
			Commit:             result.Result.Commit,
			Revision:           result.Result.Revision,
			Sync:               result.Result.SyncState,
			IndexUpdated:       result.IndexUpdated,
			Entry:              result.Entry,
			Warnings:           result.Warnings,
			ConflictCandidates: result.ConflictCandidates,
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(payload); err != nil {
			return fail(stderr, "add", memerr.Wrap(memerr.IOFailed, err, "cannot write JSON output"))
		}
		return ExitOK
	}

	fmt.Fprintf(stdout, "transaction: %s\ncommit: %s\nrevision: %s\nsync: %s\nfile: %s\nline: %d\nindexUpdated: %t\n",
		result.Result.TransactionID, result.Result.Commit, result.Result.Revision, result.Result.SyncState,
		result.Entry.FilePath, result.Entry.LineNumber, result.IndexUpdated)
	printEntryWarnings(stdout, result.Warnings, result.ConflictCandidates)
	return ExitOK
}

func printEntryWarnings(stdout io.Writer, warnings []string, conflicts []app.ConflictCandidateDTO) {
	for _, w := range warnings {
		fmt.Fprintf(stdout, "warning: %s\n", w)
	}
	for _, c := range conflicts {
		fmt.Fprintf(stdout, "warning: potential conflict with %s (%s:%d, %s)\n",
			c.EntryID, c.FilePath, c.LineNumber, c.Reason)
	}
}

// runReplace implements `replace <path> (--id ENTRY_ID | --target-line RAW_LINE)
// --fact TEXT [--detail LINE ... | --clear-details] [--until YYYY-MM-DD | --clear-until]
// [--kind state|procedural|event] [--status verified|hypothesis]
// [--anchors LIST | --clear-anchors] [--verified] [--base FILE_REV]
// [--agent NAME] [--sid ID] [--json]`.
func runReplace(args []string, stdout, stderr io.Writer) int {
	var relPath string
	var entryID string
	var targetLine string
	idSet := false
	targetLineSet := false
	var fact string
	factSet := false
	var detailLines []string
	detailSet := false
	clearDetails := false
	var until string
	untilSet := false
	clearUntil := false
	var kind string
	var status string
	var anchorsRaw string
	anchorsSet := false
	clearAnchors := false
	verified := false
	var base string
	var agent string
	var sid string
	jsonMode := false

	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--json":
			jsonMode = true
		case arg == "--clear-details":
			clearDetails = true
		case arg == "--clear-until":
			clearUntil = true
		case arg == "--clear-anchors":
			clearAnchors = true
		case arg == "--verified":
			verified = true
		case arg == "--id" || arg == "--target-line" || arg == "--fact" || arg == "--detail" || arg == "--until" || arg == "--kind" || arg == "--status" || arg == "--anchors" || arg == "--base" || arg == "--agent" || arg == "--sid":
			if index+1 >= len(args) {
				return usageError(stderr, "replace", arg+" requires a value")
			}
			index++
			switch arg {
			case "--id":
				entryID, idSet = args[index], true
			case "--target-line":
				targetLine, targetLineSet = args[index], true
			case "--fact":
				fact, factSet = args[index], true
			case "--detail":
				detailLines = append(detailLines, args[index])
				detailSet = true
			case "--until":
				until, untilSet = args[index], true
			case "--kind":
				kind = args[index]
			case "--status":
				status = args[index]
			case "--anchors":
				anchorsRaw, anchorsSet = args[index], true
			case "--base":
				base = args[index]
			case "--agent":
				agent = args[index]
			case "--sid":
				sid = args[index]
			}
		case strings.HasPrefix(arg, "--id="):
			entryID, idSet = strings.TrimPrefix(arg, "--id="), true
		case strings.HasPrefix(arg, "--target-line="):
			targetLine, targetLineSet = strings.TrimPrefix(arg, "--target-line="), true
		case strings.HasPrefix(arg, "--fact="):
			fact, factSet = strings.TrimPrefix(arg, "--fact="), true
		case strings.HasPrefix(arg, "--detail="):
			detailLines = append(detailLines, strings.TrimPrefix(arg, "--detail="))
			detailSet = true
		case strings.HasPrefix(arg, "--until="):
			until, untilSet = strings.TrimPrefix(arg, "--until="), true
		case strings.HasPrefix(arg, "--kind="):
			kind = strings.TrimPrefix(arg, "--kind=")
		case strings.HasPrefix(arg, "--status="):
			status = strings.TrimPrefix(arg, "--status=")
		case strings.HasPrefix(arg, "--anchors="):
			anchorsRaw, anchorsSet = strings.TrimPrefix(arg, "--anchors="), true
		case strings.HasPrefix(arg, "--base="):
			base = strings.TrimPrefix(arg, "--base=")
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "--sid="):
			sid = strings.TrimPrefix(arg, "--sid=")
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "replace", fmt.Sprintf("unknown flag %q", arg))
		case relPath == "":
			relPath = arg
		default:
			return usageError(stderr, "replace", fmt.Sprintf("unexpected argument %q", arg))
		}
	}

	if relPath == "" {
		return usageError(stderr, "replace", "missing required <path> argument")
	}
	if idSet == targetLineSet {
		return usageError(stderr, "replace", "exactly one of --id or --target-line is required")
	}
	if !factSet || strings.TrimSpace(fact) == "" {
		return usageError(stderr, "replace", "missing required --fact text")
	}
	if detailSet && clearDetails {
		return usageError(stderr, "replace", "--detail and --clear-details are mutually exclusive")
	}
	if untilSet && clearUntil {
		return usageError(stderr, "replace", "--until and --clear-until are mutually exclusive")
	}
	if anchorsSet && clearAnchors {
		return usageError(stderr, "replace", "--anchors and --clear-anchors are mutually exclusive")
	}

	var detailsPtr *[]string
	if clearDetails {
		empty := []string{}
		detailsPtr = &empty
	} else if detailSet {
		detailsPtr = &detailLines
	}
	var untilPtr *string
	if clearUntil {
		empty := ""
		untilPtr = &empty
	} else if untilSet {
		untilPtr = &until
	}
	var anchorsPtr *[]string
	if clearAnchors {
		empty := []string{}
		anchorsPtr = &empty
	} else if anchorsSet {
		list := make([]string, 0)
		for _, part := range strings.Split(anchorsRaw, ",") {
			list = append(list, strings.TrimSpace(part))
		}
		anchorsPtr = &list
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "replace", err)
	}
	service := app.New(cfg)
	if cfg.BackgroundSync {
		service.EnableBackgroundSync()
	}
	resolvedAgent := hookio.ResolveAgent(agent, os.Getenv)
	resolvedSID, sidOrigin := hookio.ResolveSIDWithOrigin(sid, os.Getenv, hookio.Input{})
	resolvedSID = hookio.NormalizeSID(resolvedSID, resolvedAgent)
	if hookio.HasControlChar(resolvedSID) {
		return fail(stderr, "replace", memerr.New(memerr.InvalidArgument, "sid contains a control character"))
	}
	result, err := service.ReplaceEntry(context.Background(), app.ReplaceEntryRequest{
		FilePath:         relPath,
		EntryID:          entryID,
		TargetRawLine:    targetLine,
		ExpectedRevision: base,
		FactText:         fact,
		DetailLines:      detailsPtr,
		Until:            untilPtr,
		Kind:             kind,
		Status:           status,
		Anchors:          anchorsPtr,
		Verified:         verified,
		Agent:            resolvedAgent,
		SessionID:        resolvedSID,
		SessionOrigin:    sidOrigin,
		Device:           hookio.ResolveDevice(os.Getenv),
	})
	if err != nil {
		return fail(stderr, "replace", err)
	}

	if jsonMode {
		payload := struct {
			Transaction        string                     `json:"transaction"`
			Commit             string                     `json:"commit"`
			Revision           string                     `json:"revision"`
			Sync               string                     `json:"sync"`
			Entry              app.MemoryEntryDTO         `json:"entry"`
			Warnings           []string                   `json:"warnings,omitempty"`
			ConflictCandidates []app.ConflictCandidateDTO `json:"conflictCandidates,omitempty"`
		}{
			Transaction:        result.Result.TransactionID,
			Commit:             result.Result.Commit,
			Revision:           result.Result.Revision,
			Sync:               result.Result.SyncState,
			Entry:              result.Entry,
			Warnings:           result.Warnings,
			ConflictCandidates: result.ConflictCandidates,
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(payload); err != nil {
			return fail(stderr, "replace", memerr.Wrap(memerr.IOFailed, err, "cannot write JSON output"))
		}
		return ExitOK
	}

	fmt.Fprintf(stdout, "transaction: %s\ncommit: %s\nrevision: %s\nsync: %s\nfile: %s\nline: %d\nid: %s\n",
		result.Result.TransactionID, result.Result.Commit, result.Result.Revision, result.Result.SyncState,
		result.Entry.FilePath, result.Entry.LineNumber, result.Entry.ID)
	printEntryWarnings(stdout, result.Warnings, result.ConflictCandidates)
	return ExitOK
}

// runRm implements `rm <path> (--id ENTRY_ID | --target-line RAW_LINE)
// [--reason TEXT] [--base FILE_REV] [--force-delete-event]
// [--agent NAME] [--sid ID] [--json]`.
func runRm(args []string, stdout, stderr io.Writer) int {
	var relPath string
	var entryID string
	var targetLine string
	idSet := false
	targetLineSet := false
	var reason string
	var base string
	forceDeleteEvent := false
	var agent string
	var sid string
	jsonMode := false

	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--json":
			jsonMode = true
		case arg == "--force-delete-event":
			forceDeleteEvent = true
		case arg == "--id" || arg == "--target-line" || arg == "--reason" || arg == "--base" || arg == "--agent" || arg == "--sid":
			if index+1 >= len(args) {
				return usageError(stderr, "rm", arg+" requires a value")
			}
			index++
			switch arg {
			case "--id":
				entryID, idSet = args[index], true
			case "--target-line":
				targetLine, targetLineSet = args[index], true
			case "--reason":
				reason = args[index]
			case "--base":
				base = args[index]
			case "--agent":
				agent = args[index]
			case "--sid":
				sid = args[index]
			}
		case strings.HasPrefix(arg, "--id="):
			entryID, idSet = strings.TrimPrefix(arg, "--id="), true
		case strings.HasPrefix(arg, "--target-line="):
			targetLine, targetLineSet = strings.TrimPrefix(arg, "--target-line="), true
		case strings.HasPrefix(arg, "--reason="):
			reason = strings.TrimPrefix(arg, "--reason=")
		case strings.HasPrefix(arg, "--base="):
			base = strings.TrimPrefix(arg, "--base=")
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "--sid="):
			sid = strings.TrimPrefix(arg, "--sid=")
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "rm", fmt.Sprintf("unknown flag %q", arg))
		case relPath == "":
			relPath = arg
		default:
			return usageError(stderr, "rm", fmt.Sprintf("unexpected argument %q", arg))
		}
	}

	if relPath == "" {
		return usageError(stderr, "rm", "missing required <path> argument")
	}
	if idSet == targetLineSet {
		return usageError(stderr, "rm", "exactly one of --id or --target-line is required")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "rm", err)
	}
	service := app.New(cfg)
	if cfg.BackgroundSync {
		service.EnableBackgroundSync()
	}
	resolvedAgent := hookio.ResolveAgent(agent, os.Getenv)
	resolvedSID, sidOrigin := hookio.ResolveSIDWithOrigin(sid, os.Getenv, hookio.Input{})
	resolvedSID = hookio.NormalizeSID(resolvedSID, resolvedAgent)
	if hookio.HasControlChar(resolvedSID) {
		return fail(stderr, "rm", memerr.New(memerr.InvalidArgument, "sid contains a control character"))
	}
	result, err := service.RemoveEntry(context.Background(), app.RemoveEntryRequest{
		FilePath:         relPath,
		EntryID:          entryID,
		TargetRawLine:    targetLine,
		ExpectedRevision: base,
		Reason:           reason,
		ForceDeleteEvent: forceDeleteEvent,
		Agent:            resolvedAgent,
		SessionID:        resolvedSID,
		SessionOrigin:    sidOrigin,
		Device:           hookio.ResolveDevice(os.Getenv),
	})
	if err != nil {
		return fail(stderr, "rm", err)
	}

	if jsonMode {
		payload := struct {
			Transaction  string   `json:"transaction"`
			Commit       string   `json:"commit"`
			Revision     string   `json:"revision"`
			Sync         string   `json:"sync"`
			ChangedFiles []string `json:"changedFiles"`
		}{
			Transaction:  result.TransactionID,
			Commit:       result.Commit,
			Revision:     result.Revision,
			Sync:         result.SyncState,
			ChangedFiles: result.ChangedFiles,
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(payload); err != nil {
			return fail(stderr, "rm", memerr.Wrap(memerr.IOFailed, err, "cannot write JSON output"))
		}
		return ExitOK
	}

	fmt.Fprintf(stdout, "transaction: %s\ncommit: %s\nrevision: %s\nsync: %s\n",
		result.TransactionID, result.Commit, result.Revision, result.SyncState)
	return ExitOK
}

// runSync implements `sync --wait` for foreground remote synchronization,
// `sync --capture` for explicit serial external edits, and `sync --corpus-only`
// for local session-corpus snapshotting without touching Git or remotes. The
// automatic Hook path and background derivation belong to A-5.
func runSync(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	capture := false
	wait := false
	corpusOnly := false
	useStdin := false
	agy := false
	agent := ""
	sid := ""
	transcript := ""

	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--capture":
			capture = true
		case arg == "--wait":
			wait = true
		case arg == "--corpus-only":
			corpusOnly = true
		case arg == "--stdin":
			useStdin = true
		case arg == "--agy":
			agy = true
		case arg == "--agent" || arg == "--sid" || arg == "--transcript":
			if index+1 >= len(args) {
				return usageError(stderr, "sync", arg+" requires a value")
			}
			index++
			switch arg {
			case "--agent":
				agent = args[index]
			case "--sid":
				sid = args[index]
			default:
				transcript = args[index]
			}
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "--sid="):
			sid = strings.TrimPrefix(arg, "--sid=")
		case strings.HasPrefix(arg, "--transcript="):
			transcript = strings.TrimPrefix(arg, "--transcript=")
		default:
			return usageError(stderr, "sync", fmt.Sprintf("unknown argument %q", arg))
		}
	}

	if corpusOnly && (capture || wait) {
		return usageError(stderr, "sync", "--corpus-only cannot be combined with --wait or --capture")
	}

	emitStop := func() bool {
		if !agy {
			return true
		}
		if err := hookio.EncodeStopDecision(stdout); err != nil {
			_ = fail(stderr, "sync", err)
			return false
		}
		return true
	}

	var payload hookio.Input
	if useStdin {
		input, err := hookio.ReadInput(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "memctl sync: %v\n", err)
			emitStop()
			return ExitUsageError
		}
		payload = input
	}

	if useStdin && payload.IsSubagentOrWorkflow() && !hookio.IncludeSubagents(os.Getenv) {
		if !emitStop() {
			return ExitError
		}
		return ExitOK
	}

	// The local session digest is written before the remote path starts so a
	// slow or failing synchronization never costs the turn's distillation.
	if cfg, err := loadConfig(); err == nil {
		collectCorpusFromHook(cfg, agent, sid, transcript, payload)
	}

	if corpusOnly {
		if !emitStop() {
			return ExitError
		}
		return ExitOK
	}

	if !capture && !wait {
		code := runBackgroundSync(stdout, stderr)
		if !emitStop() {
			return ExitError
		}
		return code
	}

	cfg, err := loadConfig()
	if err != nil {
		emitStop()
		return fail(stderr, "sync", err)
	}
	service := app.New(cfg)
	ctx := context.Background()

	if capture {
		// The capture commit carries the same Agent/SID provenance as a
		// managed write, using the documented SID priority including the
		// session id in a --stdin Hook payload.
		resolvedAgent := hookio.ResolveAgent(agent, os.Getenv)
		resolvedSID := hookio.NormalizeSID(hookio.ResolveSID(sid, os.Getenv, payload), resolvedAgent)
		if hookio.HasControlChar(resolvedSID) {
			emitStop()
			return fail(stderr, "sync", memerr.New(memerr.InvalidArgument, "sid contains a control character"))
		}
		result, err := service.Capture(ctx,
			resolvedAgent,
			resolvedSID,
			hookio.ResolveDevice(os.Getenv))
		if err != nil {
			emitStop()
			return fail(stderr, "sync", err)
		}
		if !agy {
			if result.Commit == "" {
				fmt.Fprintln(stdout, "nothing to capture")
			} else {
				fmt.Fprintf(stdout, "transaction: %s\ncommit: %s\nrevision: %s\nchanged: %s\nsync: %s\n",
					result.TransactionID, result.Commit, result.Revision, strings.Join(result.ChangedFiles, ", "), result.SyncState)
			}
		}
		// A capture is a new local commit, so the automatic path gets the
		// same best-effort background push as a managed write. An explicit
		// --wait below performs the foreground sync instead.
		if result.Commit != "" && !wait && cfg.BackgroundSync {
			_ = service.BeginBackgroundSync()
		}
	}

	if wait {
		background := os.Getenv("MEMCTL_SYNC_BACKGROUND") == "1"
		result, err := service.SyncWithOptions(ctx, app.SyncOptions{Interactive: hasTerminal(), Background: background})
		if agy {
			if !emitStop() {
				return ExitError
			}
		} else if !background {
			printSyncResult(stdout, result)
		}
		if err != nil {
			if background {
				// A detached worker must not surface a failure to the hook caller.
				return ExitOK
			}
			return fail(stderr, "sync", err)
		}
	} else if !emitStop() {
		return ExitError
	}
	return ExitOK
}

// runBackgroundSync implements the automatic `sync` and `end` Hook path: it
// starts a detached worker and returns immediately. Hook callers always get
// exit code 0 so a busy or offline repository does not block the host.
func runBackgroundSync(stdout, stderr io.Writer) int {
	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "sync", err)
	}
	if !cfg.BackgroundSync {
		return ExitOK
	}
	service := app.New(cfg)
	if service.ShouldSkipBackgroundSync(context.Background()) {
		return ExitOK
	}
	if err := service.BeginBackgroundSync(); err != nil {
		fmt.Fprintf(stderr, "memctl sync: background sync was not started: %v\n", err)
	}
	return ExitOK
}

// runEnd implements `end --agent NAME --sid ID --stdin`, the SessionEnd hook.
func runEnd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	useStdin := false
	agent := ""
	sid := ""
	transcript := ""
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--stdin":
			useStdin = true
		case arg == "--agent" || arg == "--sid" || arg == "--transcript":
			if index+1 >= len(args) {
				return usageError(stderr, "end", arg+" requires a value")
			}
			index++
			switch arg {
			case "--agent":
				agent = args[index]
			case "--sid":
				sid = args[index]
			default:
				transcript = args[index]
			}
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "--sid="):
			sid = strings.TrimPrefix(arg, "--sid=")
		case strings.HasPrefix(arg, "--transcript="):
			transcript = strings.TrimPrefix(arg, "--transcript=")
		default:
			return usageError(stderr, "end", fmt.Sprintf("unknown argument %q", arg))
		}
	}
	var payload hookio.Input
	if useStdin {
		input, err := hookio.ReadInput(stdin)
		if err != nil {
			// A malformed payload is a usage error, matching the other Hook
			// commands. It still never blocks the host's shutdown path.
			fmt.Fprintf(stderr, "memctl end: %v\n", err)
			return ExitUsageError
		}
		payload = input
	}
	if useStdin && payload.IsSubagentOrWorkflow() && !hookio.IncludeSubagents(os.Getenv) {
		return ExitOK
	}
	if cfg, err := loadConfig(); err == nil {
		collectCorpusFromHook(cfg, agent, sid, transcript, payload)
	}
	return runBackgroundSync(stdout, stderr)
}

func printSyncResult(stdout io.Writer, result app.SyncResult) {
	if result.Branch != "" {
		fmt.Fprintf(stdout, "branch: %s\n", result.Branch)
	}
	if result.Head != "" {
		fmt.Fprintf(stdout, "head: %s\n", result.Head)
	}
	fmt.Fprintf(stdout, "remote: %s\nlocal: %s\n", result.RemoteState, result.LocalState)
	if result.ReasonCode != "" {
		fmt.Fprintf(stdout, "reason: %s\n", result.ReasonCode)
	}
	if result.ConflictID != "" {
		fmt.Fprintf(stdout, "conflict: %s\n", result.ConflictID)
	}
	if result.HasRemote {
		fmt.Fprintf(stdout, "ahead: %d\nbehind: %d\n", result.Ahead, result.Behind)
	}
}

// resolvePayload is the `resolve --apply FILE` input shape.
type resolvePayload struct {
	BaseRevision  string `json:"baseRevision"`
	ResolvedFiles []struct {
		Path       string `json:"path"`
		Action     string `json:"action"`
		RawContent string `json:"rawContent"`
	} `json:"resolvedFiles"`
}

// runResolve implements `resolve [--json]`, `resolve --apply FILE --conflict ID`
// and `resolve --abort --conflict ID`. The view, apply and abort modes are
// mutually exclusive.
func runResolve(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	applyFile := ""
	abort := false
	conflictID := ""

	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--json":
			asJSON = true
		case arg == "--abort":
			abort = true
		case arg == "--apply" || arg == "--conflict":
			if index+1 >= len(args) {
				return usageError(stderr, "resolve", arg+" requires a value")
			}
			index++
			if arg == "--apply" {
				applyFile = args[index]
			} else {
				conflictID = args[index]
			}
		case strings.HasPrefix(arg, "--apply="):
			applyFile = strings.TrimPrefix(arg, "--apply=")
		case strings.HasPrefix(arg, "--conflict="):
			conflictID = strings.TrimPrefix(arg, "--conflict=")
		default:
			return usageError(stderr, "resolve", fmt.Sprintf("unknown argument %q", arg))
		}
	}
	if abort && applyFile != "" {
		return usageError(stderr, "resolve", "--abort and --apply are mutually exclusive")
	}
	if (abort || applyFile != "") && conflictID == "" {
		return usageError(stderr, "resolve", "--apply and --abort require --conflict ID")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "resolve", err)
	}
	service := app.New(cfg)
	ctx := context.Background()

	if abort {
		result, err := service.ResolveAbort(ctx, conflictID)
		if asJSON {
			if encodeErr := encodeJSON(stdout, resolveOutcome(result)); encodeErr != nil {
				return fail(stderr, "resolve", encodeErr)
			}
		} else {
			printResolveResult(stdout, result)
		}
		if err != nil {
			return fail(stderr, "resolve", err)
		}
		return ExitOK
	}

	if applyFile == "" {
		view, err := service.ResolveStatus(ctx)
		if err != nil {
			return fail(stderr, "resolve", err)
		}
		if asJSON {
			if err := encodeJSON(stdout, view); err != nil {
				return fail(stderr, "resolve", err)
			}
		} else {
			printConflict(stdout, view)
		}
		return ExitOK
	}

	payload, err := readResolvePayload(applyFile)
	if err != nil {
		return fail(stderr, "resolve", err)
	}
	resolved := make([]app.ResolvedFile, 0, len(payload.ResolvedFiles))
	for _, file := range payload.ResolvedFiles {
		resolved = append(resolved, app.ResolvedFile{
			Path:       file.Path,
			Action:     app.ChangeAction(file.Action),
			RawContent: file.RawContent,
		})
	}
	result, err := service.ResolveApply(ctx, hasTerminal(), conflictID, payload.BaseRevision, resolved)
	if asJSON {
		if encodeErr := encodeJSON(stdout, resolveOutcome(result)); encodeErr != nil {
			return fail(stderr, "resolve", encodeErr)
		}
	} else {
		printResolveResult(stdout, result)
	}
	if err != nil {
		return fail(stderr, "resolve", err)
	}
	return ExitOK
}

func readResolvePayload(path string) (resolvePayload, error) {
	if path == "-" {
		return resolvePayload{}, memerr.New(memerr.InvalidArgument, "resolve --apply reads a file path, not stdin")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return resolvePayload{}, memerr.Wrap(memerr.IOFailed, err, "cannot read the resolve payload %s", path)
	}
	if len(data) > 8<<20 {
		return resolvePayload{}, memerr.New(memerr.LimitExceeded, "the resolve payload exceeds the 8 MiB limit")
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var payload resolvePayload
	if err := decoder.Decode(&payload); err != nil {
		return resolvePayload{}, memerr.Wrap(memerr.InvalidArgument, err, "the resolve payload is not valid JSON")
	}
	return payload, nil
}

// resolveOutcome is the JSON shape of a resolve step.
type resolveOutcomePayload struct {
	ConflictID  string            `json:"conflictId,omitempty"`
	Head        string            `json:"head,omitempty"`
	RemoteState string            `json:"remoteState"`
	Conflict    *app.ConflictView `json:"conflict,omitempty"`
}

func resolveOutcome(result app.ResolveResult) resolveOutcomePayload {
	return resolveOutcomePayload{
		ConflictID:  result.ConflictID,
		Head:        result.Head,
		RemoteState: result.RemoteState,
		Conflict:    result.Conflict,
	}
}

func printResolveResult(stdout io.Writer, result app.ResolveResult) {
	if result.Head != "" {
		fmt.Fprintf(stdout, "head: %s\n", result.Head)
	}
	fmt.Fprintf(stdout, "remote: %s\n", result.RemoteState)
	if result.ConflictID != "" {
		fmt.Fprintf(stdout, "conflict: %s\n", result.ConflictID)
	}
}

func printConflict(stdout io.Writer, view app.ConflictView) {
	fmt.Fprintf(stdout, "conflict: %s\nphase: %s\nupstream: %s\nreplay: %s\n", view.ConflictID, view.Phase, view.UpstreamHead, view.ReplayCommit)
	for _, file := range view.Files {
		fmt.Fprintf(stdout, "file: %s (%s) base=%s onto=%s replayed=%s\n",
			file.Path, file.Kind, sideState(file.Base), sideState(file.Onto), sideState(file.Replayed))
	}
}

func sideState(side app.ConflictSideView) string {
	if !side.Exists {
		return "absent"
	}
	if side.Binary {
		return "binary"
	}
	return "present"
}

func encodeJSON(stdout io.Writer, value any) error {
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return memerr.Wrap(memerr.IOFailed, err, "cannot write JSON output")
	}
	return nil
}

// runRecover implements `recover --status | --rollback`.
func runRecover(args []string, stdout, stderr io.Writer) int {
	showStatus := false
	rollback := false
	for _, arg := range args {
		switch arg {
		case "--status":
			showStatus = true
		case "--rollback":
			rollback = true
		default:
			return usageError(stderr, "recover", fmt.Sprintf("unknown flag %q", arg))
		}
	}
	if showStatus == rollback {
		return usageError(stderr, "recover", "exactly one of --status or --rollback is required")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "recover", err)
	}
	service := app.New(cfg)
	ctx := context.Background()
	var status app.RecoverStatus
	if showStatus {
		status, err = service.RecoverStatus(ctx)
	} else {
		status, err = service.RecoverRollback(ctx)
	}
	printRecoverStatus(stdout, status)
	if err != nil {
		return fail(stderr, "recover", err)
	}
	return ExitOK
}

func printRecoverStatus(stdout io.Writer, status app.RecoverStatus) {
	if len(status.Transactions) == 0 {
		fmt.Fprintln(stdout, "no unfinished transactions")
		return
	}
	for _, tx := range status.Transactions {
		fmt.Fprintf(stdout, "transaction: %s started: %s originalHead: %s\n", tx.ID, tx.StartedAt, tx.OriginalHead)
		switch {
		case tx.Commit != "":
			fmt.Fprintf(stdout, "  resolved by commit: %s\n", tx.Commit)
		case tx.Resolved:
			fmt.Fprintln(stdout, "  rolled back")
		}
		if tx.Reason != "" {
			fmt.Fprintf(stdout, "  reason: %s\n", tx.Reason)
		}
		for _, file := range tx.Files {
			fmt.Fprintf(stdout, "  file: %s %s\n", file.Path, file.State)
		}
	}
}

// readLimited reads stdin up to limit+1 bytes and rejects anything larger
// instead of truncating it.
func readLimited(stdin io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(stdin, limit+1))
	if err != nil {
		return nil, memerr.Wrap(memerr.IOFailed, err, "cannot read stdin")
	}
	if int64(len(data)) > limit {
		return nil, memerr.New(memerr.LimitExceeded, "stdin exceeds the %d byte text limit", limit)
	}
	return data, nil
}

func loadConfig() (config.Config, error) {
	return config.Load(os.Getenv)
}
func usageError(stderr io.Writer, cmd, message string) int {
	fmt.Fprintf(stderr, "memctl %s: %s\n", cmd, message)
	if _, ok := lookupHelpCommand(cmd); ok {
		fmt.Fprintf(stderr, "Run \"memctl help %s\" for usage.\n", cmd)
	}
	return ExitUsageError
}

func fail(stderr io.Writer, cmd string, err error) int {
	if contractErr, ok := memerr.As(err); ok {
		fmt.Fprintf(stderr, "memctl %s: %s: %s\n", cmd, contractErr.Code, contractErr.Message)
	} else {
		fmt.Fprintf(stderr, "memctl %s: %v\n", cmd, err)
	}
	return ExitError
}
