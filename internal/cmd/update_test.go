package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chatwoot/cli/internal/config"
	"github.com/chatwoot/cli/internal/output"
	"github.com/chatwoot/cli/internal/update"
)

// newVersionApp returns an app at version, and a source whose latest release
// is 0.9.0 and has no files to download.
func newVersionApp(t *testing.T, version, format string) (*App, update.Source, *bytes.Buffer) {
	t.Helper()
	if config.IsDev {
		t.Skip("dev builds don't update")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/releases/tag/v0.9.0", http.StatusFound)
	}))
	t.Cleanup(server.Close)

	var out bytes.Buffer
	printer := output.NewPrinter(format, true, false)
	printer.Writer = &out
	return &App{Printer: printer, Version: version}, update.Source{URL: server.URL}, &out
}

func TestUpdateWhenUpToDate(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	app, source, out := newVersionApp(t, "0.9.0", "text")
	if err := runUpdate(app, source, missing); err != nil {
		t.Fatalf("runUpdate: %v", err)
	}
	if got := out.String(); got != "chatwoot 0.9.0 is up to date.\n" {
		t.Errorf("got %q", got)
	}

	app, source, out = newVersionApp(t, "0.9.0", "json")
	if err := runUpdate(app, source, missing); err != nil {
		t.Fatalf("runUpdate: %v", err)
	}
	var got updateResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if want := (updateResult{PreviousVersion: "0.9.0", Version: "0.9.0"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestUpdateFailures(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "chatwoot")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	for version, wantErr := range map[string]string{"dev": "dev build", "0.8.2": "update failed"} {
		app, source, out := newVersionApp(t, version, "text")
		if err := runUpdate(app, source, exe); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: error = %v, want %q", version, err, wantErr)
		}
		if out.Len() != 0 {
			t.Errorf("%s: printed %q", version, out)
		}
	}
}

func TestVersionCheck(t *testing.T) {
	for version, want := range map[string]string{
		"0.8.2":  "chatwoot v0.8.2\nLatest: v0.9.0\n\nUpdate available. Run chatwoot update\n",
		"0.9.0":  "chatwoot v0.9.0\nLatest: v0.9.0\n\nUp to date.\n",
		"0.10.0": "chatwoot v0.10.0\nLatest: v0.9.0\n\nUp to date.\n",
		"dev":    "chatwoot dev\nLatest: v0.9.0\n\nRunning a dev build.\n",
	} {
		app, source, out := newVersionApp(t, version, "text")
		if err := checkVersion(app, source); err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		if out.String() != want {
			t.Errorf("%s: got %q, want %q", version, out, want)
		}
	}
}

func TestWantsUpdateNotice(t *testing.T) {
	cases := []struct {
		name    string
		cli     CLI
		command string
		env     string
		want    bool
	}{
		{name: "text", cli: CLI{Output: "text"}, command: "convs", want: true},
		{name: "json", cli: CLI{Output: "json"}, command: "convs"},
		{name: "csv", cli: CLI{Output: "csv"}, command: "convs"},
		{name: "quiet", cli: CLI{Output: "text", Quiet: true}, command: "convs"},
		{name: "ci", cli: CLI{Output: "text"}, command: "convs", env: "CI"},
		{name: "turned off", cli: CLI{Output: "text"}, command: "convs", env: noUpdateCheckEnv},
		{name: "completion", cli: CLI{Output: "text"}, command: "completion <shell>"},
		{name: "update", cli: CLI{Output: "text"}, command: "update"},
		{name: "version", cli: CLI{Output: "text"}, command: "version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CI", "")
			t.Setenv(noUpdateCheckEnv, "")
			if tc.env != "" {
				t.Setenv(tc.env, "1")
			}
			if got := wantsUpdateNotice(&tc.cli, tc.command); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
