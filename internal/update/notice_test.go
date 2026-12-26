package update

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingSource serves latest and counts requests. An empty latest fails.
func countingSource(t *testing.T, latest string) (Source, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if latest == "" {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		http.Redirect(w, r, "/releases/tag/v"+latest, http.StatusFound)
	}))
	t.Cleanup(server.Close)
	return Source{URL: server.URL}, &requests
}

func finish(source Source, current, statePath string) string {
	var out bytes.Buffer
	StartNotice(source, current, statePath).Finish(&out)
	return out.String()
}

func TestNoticeChecksOnceADay(t *testing.T) {
	source, requests := countingSource(t, "0.9.0")
	statePath := filepath.Join(t.TempDir(), "new-dir", "update-check.json")

	for run := 1; run <= 2; run++ {
		if out := finish(source, "0.8.2", statePath); !strings.Contains(out, "0.8.2 → 0.9.0. Run chatwoot update") {
			t.Errorf("run %d: got %q, want a notice", run, out)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}

	if out := finish(source, "0.9.0", statePath); out != "" {
		t.Errorf("after the update: got %q, want nothing", out)
	}

	writeState(statePath, checkState{CheckedAt: time.Now().Add(-checkInterval).Unix(), Latest: "0.9.0"})
	finish(source, "0.8.2", statePath)
	if got := requests.Load(); got != 2 {
		t.Errorf("requests after a day = %d, want 2", got)
	}
}

func TestNoticeStaysSilentWhenTheCheckFails(t *testing.T) {
	source, requests := countingSource(t, "")
	statePath := filepath.Join(t.TempDir(), "update-check.json")
	for range 2 {
		if out := finish(source, "0.8.2", statePath); out != "" {
			t.Errorf("got %q, want nothing", out)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

func TestNoticeDoesNotWaitForASlowServer(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)

	start := time.Now()
	if out := finish(Source{URL: server.URL}, "0.8.2", filepath.Join(t.TempDir(), "s.json")); out != "" {
		t.Errorf("got %q, want nothing", out)
	}
	if took := time.Since(start); took > maxExitWait+2*time.Second {
		t.Errorf("Finish took %s", took)
	}
}

func TestNilNoticePrintsNothing(t *testing.T) {
	var out bytes.Buffer
	(*Notice)(nil).Finish(&out)
	if out.Len() != 0 {
		t.Errorf("got %q, want nothing", out.String())
	}
}
