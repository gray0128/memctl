package cli

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/state"
)

// runDoctor implements `doctor [--json] [--fix] [--workspace DIR [--all-projects]]` and
// `doctor --telemetry [--days N] [--json]`. The default is a read-only
// diagnosis: it reports the documented levels and returns 1 when any error-level
// issue is found, 0 otherwise. `--fix` applies the deterministic repairs through
// the managed write API; codes without a deterministic repair are refused with
// UNSUPPORTED instead of guessed.
func runDoctor(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	fix := false
	telemetry := false
	allProjects := false
	daysSet := false
	days := state.DefaultTelemetryDays
	workspace := ""
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--json":
			asJSON = true
		case arg == "--fix":
			fix = true
		case arg == "--telemetry":
			telemetry = true
		case arg == "--all-projects":
			allProjects = true
		case arg == "--days":
			if index+1 >= len(args) {
				return usageError(stderr, "doctor", "--days requires a value")
			}
			index++
			parsed, err := strconv.Atoi(args[index])
			if err != nil || parsed <= 0 {
				return usageError(stderr, "doctor", fmt.Sprintf("--days must be a positive integer, got %q", args[index]))
			}
			days = parsed
			daysSet = true
		case strings.HasPrefix(arg, "--days="):
			raw := strings.TrimPrefix(arg, "--days=")
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed <= 0 {
				return usageError(stderr, "doctor", fmt.Sprintf("--days must be a positive integer, got %q", raw))
			}
			days = parsed
			daysSet = true
		case arg == "--workspace":
			if index+1 >= len(args) {
				return usageError(stderr, "doctor", "--workspace requires a value")
			}
			index++
			workspace = args[index]
			if strings.TrimSpace(workspace) == "" {
				return usageError(stderr, "doctor", "--workspace requires a non-empty directory")
			}
		case strings.HasPrefix(arg, "--workspace="):
			workspace = strings.TrimPrefix(arg, "--workspace=")
			if strings.TrimSpace(workspace) == "" {
				return usageError(stderr, "doctor", "--workspace requires a non-empty directory")
			}
		default:
			return usageError(stderr, "doctor", fmt.Sprintf("unknown flag %q", arg))
		}
	}

	if daysSet && !telemetry {
		return usageError(stderr, "doctor", "--days requires --telemetry")
	}
	if telemetry && fix {
		return usageError(stderr, "doctor", "--telemetry cannot be combined with --fix")
	}
	if telemetry && workspace != "" {
		return usageError(stderr, "doctor", "--telemetry cannot be combined with --workspace")
	}
	if telemetry && allProjects {
		return usageError(stderr, "doctor", "--telemetry cannot be combined with --all-projects")
	}
	if allProjects && workspace == "" {
		return usageError(stderr, "doctor", "--all-projects requires --workspace")
	}

	cfg, err := loadConfig()
	if err != nil {
		return fail(stderr, "doctor", err)
	}
	service := app.New(cfg)
	if telemetry {
		summary := service.TelemetrySummary(days)
		if asJSON {
			if err := encodeJSON(stdout, summary); err != nil {
				return fail(stderr, "doctor", err)
			}
			return ExitOK
		}
		printDoctorTelemetry(stdout, summary)
		return ExitOK
	}
	ctx := context.Background()
	opts := doctor.CheckOptions{WorkspacePath: workspace, AllProjects: allProjects}
	if fix {
		return runDoctorFix(ctx, service, opts, asJSON, stdout, stderr)
	}

	report, err := service.DoctorWithOptions(ctx, opts)
	if err != nil {
		return fail(stderr, "doctor", err)
	}

	if asJSON {
		if err := encodeJSON(stdout, report); err != nil {
			return fail(stderr, "doctor", err)
		}
	} else {
		printDoctor(stdout, report)
	}
	if report.Counts.Error > 0 {
		return ExitError
	}
	return ExitOK
}

// runDoctorFix applies the deterministic repairs and reports the resulting
// diagnosis. It still returns 1 when error-level issues remain after the fix.
func runDoctorFix(ctx context.Context, service *app.App, opts doctor.CheckOptions, asJSON bool, stdout, stderr io.Writer) int {
	// The repair binds the same repository revision the caller just diagnosed.
	report, err := service.DoctorWithOptions(ctx, opts)
	if err != nil {
		return fail(stderr, "doctor", err)
	}
	result, err := service.DoctorFix(ctx, app.DoctorFixRequest{BaseRevision: report.Revision})
	if asJSON {
		payload := struct {
			Report doctor.Report       `json:"report"`
			Result *app.MutationResult `json:"result,omitempty"`
		}{Report: result.Report, Result: result.Result}
		if encodeErr := encodeJSON(stdout, payload); encodeErr != nil {
			return fail(stderr, "doctor", encodeErr)
		}
	} else {
		printDoctor(stdout, result.Report)
		if result.Result != nil {
			fmt.Fprintf(stdout, "applied: transaction %s commit %s\n", result.Result.TransactionID, result.Result.Commit)
		} else {
			fmt.Fprintln(stdout, "no deterministic fixes applied")
		}
	}
	if err != nil {
		return fail(stderr, "doctor", err)
	}
	if result.Report.Counts.Error > 0 {
		return ExitError
	}
	return ExitOK
}

func printDoctor(stdout io.Writer, report doctor.Report) {
	fmt.Fprintf(stdout, "revision: %s\ncheckedAt: %s\nerror: %d warning: %d info: %d total: %d\n",
		report.Revision, report.CheckedAt, report.Counts.Error, report.Counts.Warning, report.Counts.Info, report.Counts.Total)
	if len(report.Issues) == 0 {
		fmt.Fprintln(stdout, "no issues found")
		return
	}
	for _, issue := range report.Issues {
		location := ""
		if issue.FilePath != "" {
			location = " " + issue.FilePath
			if issue.LineNumber > 0 {
				location += fmt.Sprintf(":%d", issue.LineNumber)
			}
		}
		fmt.Fprintf(stdout, "%s %s%s: %s\n", issue.Severity, issue.Code, location, issue.Message)
		if issue.Suggestion != "" {
			fmt.Fprintf(stdout, "  suggestion: %s\n", issue.Suggestion)
		}
	}
}

func printDoctorTelemetry(stdout io.Writer, summary state.TelemetrySummary) {
	fmt.Fprintf(stdout, "telemetry (%dd: %s .. %s)\n", summary.Days, summary.Since, summary.Until)
	fmt.Fprintf(stdout, "searches: %d  reads: %d  zeroHitRate: %.1f%% (%d/%d)\n",
		summary.TotalSearches, summary.TotalReads, summary.ZeroHitRate*100, summary.ZeroHitSearches, summary.TotalSearches)
	fmt.Fprintf(stdout, "queryReformulationRate: %.1f%%  searchToReadRate: %.1f%%\n",
		summary.QueryReformulationRate*100, summary.SearchToReadRate*100)

	if len(summary.ChannelCounts) == 0 {
		fmt.Fprintln(stdout, "channels: none")
	} else {
		channels := make([]string, 0, len(summary.ChannelCounts))
		for ch := range summary.ChannelCounts {
			channels = append(channels, ch)
		}
		sort.Strings(channels)
		parts := make([]string, 0, len(channels))
		for _, ch := range channels {
			parts = append(parts, fmt.Sprintf("%s=%d", ch, summary.ChannelCounts[ch]))
		}
		fmt.Fprintf(stdout, "channels: %s\n", strings.Join(parts, " "))
	}

	if len(summary.TopZeroHitTokens) == 0 {
		fmt.Fprintln(stdout, "topZeroHitTokens: none")
	} else {
		fmt.Fprintln(stdout, "topZeroHitTokens:")
		for _, item := range summary.TopZeroHitTokens {
			fmt.Fprintf(stdout, "  %s: %d\n", item.Token, item.Count)
		}
	}
	if len(summary.HotFilesZeroSearchHits) > 0 {
		fmt.Fprintf(stdout, "hotFilesZeroSearchHits: %s\n", strings.Join(summary.HotFilesZeroSearchHits, ", "))
	}
	if len(summary.HighReadUnindexedOrUntaggedFiles) > 0 {
		fmt.Fprintf(stdout, "highReadUnindexedOrUntaggedFiles: %s\n", strings.Join(summary.HighReadUnindexedOrUntaggedFiles, ", "))
	}
}
