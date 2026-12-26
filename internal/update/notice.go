package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	checkInterval = 24 * time.Hour
	// maxExitWait is how long a finished command waits for the daily check.
	maxExitWait = time.Second
)

// Notice tells the user about a new release after a command finishes.
type Notice struct {
	current   string
	statePath string
	state     checkState
	latest    chan string // nil when the last check is recent
	cancel    context.CancelFunc
}

// checkState is the result of the last check, saved between runs.
type checkState struct {
	CheckedAt int64  `json:"checked_at"`
	Latest    string `json:"latest_version"`
}

// StartNotice reads the last check from statePath. If that check is older than
// a day, it starts a new one in the background.
func StartNotice(source Source, current, statePath string) *Notice {
	n := &Notice{current: current, statePath: statePath, state: readState(statePath)}
	age := time.Since(time.Unix(n.state.CheckedAt, 0))
	if age >= 0 && age < checkInterval {
		return n
	}

	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	n.latest = make(chan string, 1)
	go func() {
		latest, err := source.Latest(ctx)
		if err != nil {
			latest = ""
		}
		n.latest <- latest
	}()
	return n
}

// Finish prints a line to w if there is a new release. A failed check prints
// nothing, and still counts as the check for the day.
func (n *Notice) Finish(w io.Writer) {
	if n == nil {
		return
	}
	if n.latest != nil {
		select {
		case latest := <-n.latest:
			if latest != "" {
				n.state.Latest = latest
			}
		case <-time.After(maxExitWait):
		}
		n.cancel()
		n.state.CheckedAt = time.Now().Unix()
		writeState(n.statePath, n.state)
	}
	if IsNewer(n.state.Latest, n.current) {
		_, _ = fmt.Fprintf(w, "\nUpdate available: %s → %s. Run chatwoot update\n", n.current, n.state.Latest)
	}
}

func readState(path string) checkState {
	data, err := os.ReadFile(path)
	if err != nil {
		return checkState{}
	}
	var state checkState
	if err := json.Unmarshal(data, &state); err != nil || !IsRelease(state.Latest) {
		return checkState{CheckedAt: state.CheckedAt}
	}
	return state
}

// writeState ignores errors, because a failed save only means the next command
// checks again.
func writeState(path string, state checkState) {
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}
