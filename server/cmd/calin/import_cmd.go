package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"calin/internal/core"
	"calin/internal/core/importer"
	"calin/internal/files"
	"calin/internal/text"
)

func importRust(ctx context.Context, inv invocation, defaults instance, stdout io.Writer) error {
	ctx, stop := untilStopped(ctx)
	defer stop()
	home, err := defaults.ownHome(inv)
	if err != nil {
		return err
	}
	from := inv.one("from")
	if err := checkSource(from); err != nil {
		return err
	}
	_, overwrite := inv.lookup("overwrite-settings")
	report, err := importer.Run(ctx, core.NewHome(from), home, importer.Options{OverwriteSettings: overwrite})
	if err == nil || len(report.Details) > 0 {
		_, _ = fmt.Fprintln(stdout, report)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("the import was stopped; run it again to finish it")
	case err != nil:
		return caused{"the import stopped", err}
	case report.Copied+report.Updated == 0 && report.Skipped > 0:
		return errors.New("nothing could be imported")
	}
	return nil
}

// checkSource refuses a mistyped --from before anything is created.
func checkSource(from string) error {
	real, err := files.Canonicalize(from)
	if err != nil {
		return caused{"cannot import from " + from, errors.New(text.OSError(err))}
	}
	source := core.NewHome(real)
	for _, path := range []string{source.SessionsDir(), source.ReposPath(), source.RepoProposalsPath(), source.SettingsPath(), source.AutomationsPath()} {
		if _, err := os.Lstat(path); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s holds nothing to import: --from takes a Calin data directory", from)
}
