package sdk

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Chatwoot ignores team_id when a request also has assignee_id. A team change
// can also replace the assignee, so the agent request must come last.
func TestAssignSendsTeamThenAgent(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":7}`)
	}))
	defer server.Close()

	agentID := 7
	got, err := NewClient(server.URL, "token", 1).Conversations().Assign(42, &agentID, 3)
	if err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if got.ID != agentID {
		t.Errorf("returned user = %d, want %d", got.ID, agentID)
	}
	if want := []string{`{"team_id":3}`, `{"assignee_id":7}`}; !reflect.DeepEqual(bodies, want) {
		t.Errorf("request bodies = %v, want %v", bodies, want)
	}
}

func TestAssignReportsTeamSavedWhenAgentFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "assignee_id") {
			http.Error(w, `{"error":"nope"}`, http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":3}`)
	}))
	defer server.Close()

	agentID := 7
	_, err := NewClient(server.URL, "token", 1).Conversations().Assign(42, &agentID, 3)
	if err == nil {
		t.Fatal("want an error when the agent request fails")
	}
	if !strings.Contains(err.Error(), "team 3 was assigned, but agent 7 was not") {
		t.Errorf("error = %q, want it to say the team was assigned", err)
	}
}

// For an unknown agent id, Chatwoot removes the assignee and answers with null.
func TestAssignFailsWhenAgentIsUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(body), "team_id") {
			_, _ = io.WriteString(w, `{"id":3}`)
			return
		}
		_, _ = io.WriteString(w, `null`)
	}))
	defer server.Close()

	cases := []struct {
		name   string
		teamID int
		want   string
	}{
		{"agent only", 0, "agent 999 not found; conversation 42 is now unassigned"},
		{"agent and team", 3, "team 3 was assigned, but agent 999 was not: agent 999 not found; conversation 42 is now unassigned"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agentID := 999
			_, err := NewClient(server.URL, "token", 1).Conversations().Assign(42, &agentID, tc.teamID)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestConversationSnoozedUntilIsUnixSeconds(t *testing.T) {
	cases := map[string]string{
		`{"snoozed_until":"2026-12-28T03:30:00.000Z"}`:      `1798428600`,
		`{"snoozed_until":"2026-12-28T09:00:00.000+05:30"}`: `1798428600`,
		`{"snoozed_until":1798428600}`:                      `1798428600`,
		`{"snoozed_until":null}`:                            `null`,
		`{}`:                                                `null`,
	}
	for in, want := range cases {
		var conv Conversation
		if err := json.Unmarshal([]byte(in), &conv); err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		out, err := json.Marshal(conv)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if string(got["snoozed_until"]) != want {
			t.Errorf("%s: got snoozed_until %s, want %s", in, got["snoozed_until"], want)
		}
	}
}

func TestListSendsMultipleLabelsAsOneCommaSeparatedValue(t *testing.T) {
	var rawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"meta":{},"payload":[]}}`)
	}))
	defer server.Close()

	_, err := NewClient(server.URL, "token", 1).Conversations().List(ListOptions{
		Labels: []string{"vip", "billing"},
	})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatalf("parse query %q: %v", rawQuery, err)
	}
	if got := values["labels"]; len(got) != 1 || got[0] != "vip,billing" {
		t.Errorf("labels query = %v (raw %q), want one value %q", got, rawQuery, "vip,billing")
	}
	if strings.Contains(rawQuery, "labels[]") {
		t.Errorf("raw query %q uses labels[]", rawQuery)
	}
}
