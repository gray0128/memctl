package app

import (
	"context"

	"github.com/gray0128/memctl/internal/doctor"
)

// Doctor runs the read-only repository diagnosis. It validates that the
// configured path is a Git working-tree root without requiring the entry file,
// so a missing entry point is reported as a diagnostic instead of a hard
// failure. It takes no lock and never writes to the repository, the Git index
// or HEAD.
func (a *App) Doctor(ctx context.Context) (doctor.Report, error) {
	return a.DoctorWithOptions(ctx, doctor.CheckOptions{})
}

// DoctorWithOptions runs the read-only repository diagnosis with explicit
// options such as a code workspace path for STALE_CODE_ANCHOR detection.
func (a *App) DoctorWithOptions(ctx context.Context, opts doctor.CheckOptions) (doctor.Report, error) {
	repoPath, err := a.requireRepoRoot(ctx)
	if err != nil {
		return doctor.Report{}, err
	}
	if opts.Now == nil {
		opts.Now = a.clock
	}
	return doctor.CheckWithOptions(ctx, repoPath, opts)
}
