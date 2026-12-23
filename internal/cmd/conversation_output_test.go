package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/chatwoot/cli/internal/config"
)

// runConvWrite runs a command against a stub API and returns what it wrote to
// stdout. It swaps os.Stdout before NewApp because the Printer keeps the stdout
// it was created with.
func runConvWrite(t *testing.T, cli *CLI, run func(app *App) error) string {
	t.Helper()
	setupTestEnv(t)

	responses := map[string]string{
		"/api/v1/accounts/1/conversations/55/messages":        `{"id":987,"content":"hi","conversation_id":55,"message_type":1,"private":false,"created_at":1797821060}`,
		"/api/v1/accounts/1/conversations/55/toggle_status":   "",
		"/api/v1/accounts/1/conversations/55/assignments":     "",
		"/api/v1/accounts/1/conversations/55/labels":          `{"payload":["billing","vip"]}`,
		"/api/v1/accounts/1/conversations/55/toggle_priority": "",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A public reply reads the conversation first, to check the inbox type.
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts/1/conversations/55" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":55,"meta":{"channel":"Channel::WebWidget"}}`)
			return
		}
		body, ok := responses[r.URL.Path]
		if !ok || r.Method != http.MethodPost {
			http.Error(w, "unexpected request: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
			return
		}
		if r.URL.Path == "/api/v1/accounts/1/conversations/55/toggle_status" {
			var req struct {
				Status string `json:"status"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode toggle_status body: %v", err)
			}
			body = `{"meta":{},"payload":{"success":true,"conversation_id":55,"current_status":"` + req.Status + `"}}`
		}
		if r.URL.Path == "/api/v1/accounts/1/conversations/55/assignments" {
			var req struct {
				AssigneeID int `json:"assignee_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode assignments body: %v", err)
			}
			body = `null`
			if req.AssigneeID != 0 {
				body = fmt.Sprintf(`{"id":%d}`, req.AssigneeID)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	if err := config.Save(&config.Config{BaseURL: server.URL, AccountID: 1}); err != nil {
		t.Fatalf("config.Save: %v", err)
	}

	stdout, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer func() { _ = stdout.Close() }()
	original := os.Stdout
	os.Stdout = stdout
	defer func() { os.Stdout = original }()

	app, err := NewApp(cli, false, "test")
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	if err := run(app); err != nil {
		t.Fatalf("Run: %v", err)
	}

	out, err := os.ReadFile(stdout.Name())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return string(out)
}

func TestConvWritesHonorOutputFormat(t *testing.T) {
	const snoozeUntil = "2030-01-02T00:00:00Z"
	const snoozeUntilUnix = 1893542400

	cases := []struct {
		name      string
		run       func(app *App) error
		wantJSON  map[string]any
		wantQuiet string
		wantText  string
	}{
		{
			name:      "reply",
			run:       (&ConvReplyCmd{ID: 55, Text: "hi"}).Run,
			wantJSON:  map[string]any{"id": 987.0, "conversation_id": 55.0, "content": "hi", "message_type": 1.0, "private": false},
			wantQuiet: "987\n",
			wantText:  "Sent reply on conversation 55 (message 987).\n",
		},
		{
			name:      "private note",
			run:       (&ConvReplyCmd{ID: 55, Text: "hi", Private: true}).Run,
			wantJSON:  map[string]any{"id": 987.0, "conversation_id": 55.0},
			wantQuiet: "987\n",
			wantText:  "Sent note on conversation 55 (message 987).\n",
		},
		{
			name:      "resolve",
			run:       (&ConvResolveCmd{ID: 55}).Run,
			wantJSON:  map[string]any{"id": 55.0, "status": "resolved"},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 -> resolved.\n",
		},
		{
			name:      "open",
			run:       (&ConvOpenCmd{ID: 55}).Run,
			wantJSON:  map[string]any{"id": 55.0, "status": "open"},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 -> open.\n",
		},
		{
			name:      "pending",
			run:       (&ConvPendingCmd{ID: 55}).Run,
			wantJSON:  map[string]any{"id": 55.0, "status": "pending"},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 -> pending.\n",
		},
		{
			name:      "snooze until next reply",
			run:       (&ConvSnoozeCmd{ID: 55}).Run,
			wantJSON:  map[string]any{"id": 55.0, "status": "snoozed", "snoozed_until": nil},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 -> snoozed.\n",
		},
		{
			name:      "snooze until a date",
			run:       (&ConvSnoozeCmd{ID: 55, Until: snoozeUntil}).Run,
			wantJSON:  map[string]any{"id": 55.0, "status": "snoozed", "snoozed_until": float64(snoozeUntilUnix)},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 -> snoozed (until " + formatTimestamp(snoozeUntilUnix) + ").\n",
		},
		{
			name:      "assign agent",
			run:       (&ConvAssignCmd{ID: 55, Agent: "7"}).Run,
			wantJSON:  map[string]any{"id": 55.0, "assignee_id": 7.0},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 assigned to agent 7.\n",
		},
		{
			name:      "assign team",
			run:       (&ConvAssignCmd{ID: 55, Team: 3}).Run,
			wantJSON:  map[string]any{"id": 55.0, "team_id": 3.0},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 assigned to team 3.\n",
		},
		{
			name:      "assign agent and team",
			run:       (&ConvAssignCmd{ID: 55, Agent: "7", Team: 3}).Run,
			wantJSON:  map[string]any{"id": 55.0, "assignee_id": 7.0, "team_id": 3.0},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 assigned to agent 7, team 3.\n",
		},
		{
			name:      "unassign",
			run:       (&ConvUnassignCmd{ID: 55}).Run,
			wantJSON:  map[string]any{"id": 55.0, "assignee_id": nil},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 unassigned.\n",
		},
		{
			name:      "label",
			run:       (&ConvLabelCmd{ID: 55, Labels: []string{"billing,vip"}}).Run,
			wantJSON:  map[string]any{"id": 55.0, "labels": []any{"billing", "vip"}},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 labels: billing, vip\n",
		},
		{
			name:      "priority",
			run:       (&ConvPriorityCmd{ID: 55, Level: "high"}).Run,
			wantJSON:  map[string]any{"id": 55.0, "priority": "high"},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 priority -> high.\n",
		},
		{
			name:      "clear priority",
			run:       (&ConvPriorityCmd{ID: 55, Level: "none"}).Run,
			wantJSON:  map[string]any{"id": 55.0, "priority": nil},
			wantQuiet: "55\n",
			wantText:  "Conversation 55 priority -> none.\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/json", func(t *testing.T) {
			out := runConvWrite(t, &CLI{Output: "json"}, tc.run)
			var got map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("stdout is not JSON: %v\n%s", err, out)
			}
			for key, want := range tc.wantJSON {
				value, ok := got[key]
				if !ok || !reflect.DeepEqual(value, want) {
					t.Errorf("%s = %v (present: %t), want %v", key, value, ok, want)
				}
			}
		})
		t.Run(tc.name+"/quiet wins over json", func(t *testing.T) {
			if out := runConvWrite(t, &CLI{Output: "json", Quiet: true}, tc.run); out != tc.wantQuiet {
				t.Errorf("stdout = %q, want %q", out, tc.wantQuiet)
			}
		})
		t.Run(tc.name+"/text", func(t *testing.T) {
			if out := runConvWrite(t, &CLI{Output: "text"}, tc.run); out != tc.wantText {
				t.Errorf("stdout = %q, want %q", out, tc.wantText)
			}
		})
	}
}
