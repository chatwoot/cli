package sdk

import (
	"io"
	"net/http"
	"net/http/httptest"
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
