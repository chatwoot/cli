package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chatwoot/cli/internal/config"
	"github.com/chatwoot/cli/internal/update"
	"golang.org/x/term"
)

const (
	noUpdateCheckEnv    = "CHATWOOT_NO_UPDATE_CHECK"
	updateCheckFileName = "update-check.json"
	updateTimeout       = 5 * time.Minute
	skillInstallCommand = "npx skills add chatwoot/cli"
)

type UpdateCmd struct{}

type updateResult struct {
	PreviousVersion string `json:"previous_version"`
	Version         string `json:"version"`
	Updated         bool   `json:"updated"`
}

func (c *UpdateCmd) Run(app *App) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Replace the program itself, not a symlink to it.
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	return runUpdate(app, update.GitHub, exe)
}

func runUpdate(app *App, source update.Source, exe string) error {
	if isDevBuild(app.Version) {
		return errors.New("this is a dev build, so it can't update itself")
	}
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()

	latest, err := source.Latest(ctx)
	if err != nil {
		return fmt.Errorf("update failed: %w", err)
	}
	if !update.IsNewer(latest, app.Version) {
		printUpdateResult(app, updateResult{PreviousVersion: app.Version, Version: app.Version},
			fmt.Sprintf("chatwoot %s is up to date.", app.Version))
		return nil
	}

	_, _ = fmt.Fprintf(os.Stderr, "Downloading chatwoot %s...\n", latest)
	if err := source.Install(ctx, latest, exe); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("update failed: no permission to replace %s: %w", exe, err)
		}
		return fmt.Errorf("update failed: %w", err)
	}
	printUpdateResult(app, updateResult{PreviousVersion: app.Version, Version: latest, Updated: true},
		fmt.Sprintf("Updated chatwoot %s → %s\nRelease notes: %s\n\nIf you use the agent skill, update it too:\n  %s",
			app.Version, latest, source.ReleaseURL(latest), skillInstallCommand))
	return nil
}

func printUpdateResult(app *App, result updateResult, text string) {
	if app.Printer.Format == "json" {
		app.Printer.PrintJSON(result)
		return
	}
	_, _ = fmt.Fprintln(app.Printer.Writer, text)
}

func isDevBuild(version string) bool {
	return config.IsDev || !update.IsRelease(version)
}

// StartUpdateNotice starts the daily check for a new release. It returns nil
// when the user should not see a notice.
func StartUpdateNotice(cli *CLI, version, command string) *update.Notice {
	interactive := term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	if !interactive || isDevBuild(version) || !wantsUpdateNotice(cli, command) {
		return nil
	}
	dir, err := config.ConfigDir()
	if err != nil {
		return nil
	}
	return update.StartNotice(update.GitHub, version, filepath.Join(dir, updateCheckFileName))
}

func wantsUpdateNotice(cli *CLI, command string) bool {
	if cli.Output != "text" || cli.Quiet || os.Getenv("CI") != "" || os.Getenv(noUpdateCheckEnv) != "" {
		return false
	}
	// Shells run `completion` at startup. `update` and `version` report the
	// version themselves.
	name, _, _ := strings.Cut(command, " ")
	return name != "completion" && name != "update" && name != "version"
}
