package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chatwoot/cli/internal/update"
)

const versionCheckTimeout = 10 * time.Second

// VersionCmd is `chatwoot version` — prints the CLI version. Equivalent to
// the `--version` flag, exposed as a subcommand for discoverability.
type VersionCmd struct {
	Check bool `help:"Check GitHub for a newer release."`
}

func (c *VersionCmd) Run(app *App) error {
	if !c.Check {
		_, err := fmt.Fprintln(app.Printer.Writer, app.Version)
		return err
	}
	return checkVersion(app, update.GitHub)
}

func checkVersion(app *App, source update.Source) error {
	ctx, cancel := context.WithTimeout(context.Background(), versionCheckTimeout)
	defer cancel()
	latest, err := source.Latest(ctx)
	if err != nil {
		return fmt.Errorf("check failed: %w", err)
	}

	status := "Up to date."
	switch {
	case isDevBuild(app.Version):
		status = "Running a dev build."
	case update.IsNewer(latest, app.Version):
		status = "Update available. Run chatwoot update"
	}
	_, err = fmt.Fprintf(app.Printer.Writer, "chatwoot %s\nLatest: %s\n\n%s\n",
		displayVersion(app.Version), displayVersion(latest), status)
	return err
}

func displayVersion(v string) string {
	if !update.IsRelease(v) {
		return v
	}
	return "v" + strings.TrimPrefix(v, "v")
}
