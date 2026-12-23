package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/chatwoot/cli/internal/output"
	"github.com/chatwoot/cli/internal/sdk"
)

const (
	testInboxEmail   = "support@inbox.example.com"
	testContactEmail = "teammate@example.com"
)

// replyServer is a mock Chatwoot with conversation 42 in inbox 7. It records
// every request and the body of each message sent.
type replyServer struct {
	channel      string
	contactEmail string
	messages     string // JSON array
	inboxStatus  int    // 0 means 200

	requests []string
	sent     []map[string]any
}

func (s *replyServer) app(t *testing.T, quiet bool) *App {
	t.Helper()
	setupTestEnv(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/accounts/1")
		s.requests = append(s.requests, request)
		w.Header().Set("Content-Type", "application/json")
		var body any
		switch request {
		case "GET /conversations/42":
			body = map[string]any{"id": 42, "inbox_id": 7, "meta": map[string]any{
				"channel": s.channel,
				"sender":  map[string]any{"email": s.contactEmail},
			}}
		case "GET /inboxes/7":
			if s.inboxStatus != 0 {
				w.WriteHeader(s.inboxStatus)
			}
			body = map[string]any{"id": 7, "email": testInboxEmail, "forward_to_email": "fwd@inbox.example.com"}
		case "GET /conversations/42/messages":
			payload := json.RawMessage(s.messages)
			if s.messages == "" || r.URL.Query().Has("before") {
				payload = json.RawMessage("[]")
			}
			body = map[string]any{"meta": map[string]any{}, "payload": payload}
		case "POST /conversations/42/messages":
			var msg map[string]any
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Errorf("decode message: %v", err)
			}
			s.sent = append(s.sent, msg)
			body = map[string]any{"id": 900}
		default:
			t.Errorf("unexpected request %s", request)
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(server.Close)
	return &App{
		Client:  sdk.NewClient(server.URL, "token", 1),
		Printer: output.NewPrinter("text", true, quiet),
	}
}

func runReply(app *App, cmd *ConvReplyCmd) (string, error) {
	var out bytes.Buffer
	app.Printer.Writer = &out
	err := cmd.Run(app)
	return out.String(), err
}

func assertSent(t *testing.T, s *replyServer, want map[string]any) {
	t.Helper()
	if len(s.sent) != 1 {
		t.Fatalf("sent %d messages, want 1", len(s.sent))
	}
	got, _ := json.Marshal(s.sent[0])
	wantJSON, _ := json.Marshal(want)
	if string(got) != string(wantJSON) {
		t.Errorf("sent %s, want %s", got, wantJSON)
	}
}

const incomingWithCC = `[{"id": 1, "message_type": 0, "content_attributes": {"email": {
	"from": ["sender@example.com"], "to": ["support@inbox.example.com"], "cc": ["boss@example.com"], "bcc": null}}}]`

func TestReplyGoesToEveryoneOnTheThread(t *testing.T) {
	tests := []struct {
		name         string
		contactEmail string
		messages     string
		to, cc, bcc  string
	}{
		{"last email is incoming", testContactEmail, incomingWithCC,
			"sender@example.com", "boss@example.com,teammate@example.com", ""},
		{"last email is outgoing", testContactEmail,
			`[{"id": 1, "message_type": 1, "content_attributes": {"to_emails": ["a@example.com", "b@example.com"], "cc_emails": ["c@example.com"], "bcc_emails": ["d@example.com"]}}]`,
			"a@example.com,b@example.com", "c@example.com", "d@example.com"},
		{"an earlier reply lost its recipients", testContactEmail,
			strings.TrimSuffix(incomingWithCC, "]") + `, {"id": 2, "message_type": 1, "content_attributes": {"to_emails": [], "cc_emails": [], "bcc_emails": []}}]`,
			"sender@example.com", "boss@example.com,teammate@example.com", ""},
		{"no emails yet, uses the contact", testContactEmail, "", "teammate@example.com", "", ""},
		{"last email has no To, uses the contact once", testContactEmail,
			`[{"id": 1, "message_type": 1, "content_attributes": {"to_emails": [], "cc_emails": ["c@example.com", "teammate@example.com"]}}]`,
			"teammate@example.com", "c@example.com", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &replyServer{channel: "Channel::Email", contactEmail: tt.contactEmail, messages: tt.messages}
			app := s.app(t, false)
			out, err := runReply(app, &ConvReplyCmd{ID: 42, Text: "hi"})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"content": "hi", "message_type": "outgoing"}
			for key, value := range map[string]string{"to_emails": tt.to, "cc_emails": tt.cc, "bcc_emails": tt.bcc} {
				if value == "" {
					continue
				}
				want[key] = value
				if shown := strings.ReplaceAll(value, ",", ", "); !strings.Contains(out, shown) {
					t.Errorf("output %q does not show %q", out, shown)
				}
			}
			assertSent(t, s, want)
		})
	}
}

func TestReplyWithManualRecipients(t *testing.T) {
	s := &replyServer{channel: "Channel::Email", contactEmail: testContactEmail, messages: incomingWithCC}
	app := s.app(t, false)
	cmd := &ConvReplyCmd{ID: 42, Text: "hi", To: emailsFlag{"a@example.com"}, CC: emailsFlag{"b@example.com", "c@example.com"}, BCC: emailsFlag{"d@example.com"}}
	out, err := runReply(app, cmd)
	if err != nil {
		t.Fatal(err)
	}
	assertSent(t, s, map[string]any{
		"content": "hi", "message_type": "outgoing",
		"to_emails": "a@example.com", "cc_emails": "b@example.com,c@example.com", "bcc_emails": "d@example.com",
	})
	want := "Sent reply on conversation 42 (message 900).\n  To:  a@example.com\n  CC:  b@example.com, c@example.com\n  BCC: d@example.com\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if slices.Contains(s.requests, "GET /conversations/42/messages") {
		t.Error("read the thread, want only the manual list")
	}
}

func TestReplyOutsideEmailIsUnchanged(t *testing.T) {
	t.Run("private note", func(t *testing.T) {
		s := &replyServer{channel: "Channel::Email", contactEmail: testContactEmail, messages: incomingWithCC}
		app := s.app(t, false)
		out, err := runReply(app, &ConvReplyCmd{ID: 42, Text: "hi", Private: true})
		if err != nil {
			t.Fatal(err)
		}
		assertSent(t, s, map[string]any{"content": "hi", "message_type": "outgoing", "private": true})
		if out != "Sent note on conversation 42 (message 900).\n" {
			t.Errorf("output = %q", out)
		}
		if len(s.requests) != 1 {
			t.Errorf("requests = %q, want only the message", s.requests)
		}
	})

	t.Run("other inbox type", func(t *testing.T) {
		s := &replyServer{channel: "Channel::WebWidget", contactEmail: testContactEmail}
		app := s.app(t, false)
		out, err := runReply(app, &ConvReplyCmd{ID: 42, Text: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		assertSent(t, s, map[string]any{"content": "hi", "message_type": "outgoing"})
		if out != "Sent reply on conversation 42 (message 900).\n" {
			t.Errorf("output = %q", out)
		}
	})
}

func TestReplyQuietPrintsOnlyTheID(t *testing.T) {
	s := &replyServer{channel: "Channel::Email", contactEmail: testContactEmail, messages: incomingWithCC}
	app := s.app(t, true)
	out, err := runReply(app, &ConvReplyCmd{ID: 42, Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if out != "900\n" {
		t.Errorf("output = %q, want only the message ID", out)
	}
}

func TestReplyErrorsSendNothing(t *testing.T) {
	to := emailsFlag{"a@example.com"}
	tests := []struct {
		name   string
		server replyServer
		cmd    ConvReplyCmd
		want   string
	}{
		{"cc without to", replyServer{channel: "Channel::Email"}, ConvReplyCmd{CC: to}, "--to is required"},
		{"bcc without to", replyServer{channel: "Channel::Email"}, ConvReplyCmd{BCC: to}, "--to is required"},
		{"to on a private note", replyServer{channel: "Channel::Email"}, ConvReplyCmd{To: to, Private: true}, "private note"},
		{"cc on a private note", replyServer{channel: "Channel::Email"}, ConvReplyCmd{CC: to, Private: true}, "private note"},
		{"to on another inbox type", replyServer{channel: "Channel::WebWidget"}, ConvReplyCmd{To: to}, "only work on email inboxes"},
		{"contact has no email", replyServer{channel: "Channel::Email"}, ConvReplyCmd{}, "use --to"},
		{"inbox can't be read", replyServer{channel: "Channel::Email", contactEmail: testContactEmail, inboxStatus: http.StatusForbidden}, ConvReplyCmd{}, "use --to"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := tt.server.app(t, false)
			tt.cmd.ID, tt.cmd.Text = 42, "hi"
			err := tt.cmd.Run(app)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
			if len(tt.server.sent) != 0 {
				t.Errorf("sent %v, want nothing", tt.server.sent)
			}
		})
	}
}

func TestReplyDryRunSendsNothing(t *testing.T) {
	tests := []struct {
		name  string
		cmd   ConvReplyCmd
		quiet bool
		want  string
	}{
		{"thread recipients", ConvReplyCmd{}, false,
			"Would send reply on conversation 42.\n  To:  sender@example.com\n  CC:  boss@example.com, teammate@example.com\nDry run, nothing was sent.\n"},
		{"manual recipients", ConvReplyCmd{To: emailsFlag{"a@example.com"}}, false,
			"Would send reply on conversation 42.\n  To:  a@example.com\nDry run, nothing was sent.\n"},
		{"private note", ConvReplyCmd{Private: true}, false,
			"Would send note on conversation 42.\nDry run, nothing was sent.\n"},
		{"quiet", ConvReplyCmd{}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &replyServer{channel: "Channel::Email", contactEmail: testContactEmail, messages: incomingWithCC}
			app := s.app(t, tt.quiet)
			tt.cmd.ID, tt.cmd.Text, tt.cmd.DryRun = 42, "hi", true
			out, err := runReply(app, &tt.cmd)
			if err != nil {
				t.Fatal(err)
			}
			if out != tt.want {
				t.Errorf("output = %q, want %q", out, tt.want)
			}
			if len(s.sent) != 0 {
				t.Errorf("sent %v, want nothing", s.sent)
			}
		})
	}
}

func TestReplyDryRunJSON(t *testing.T) {
	tests := []struct {
		name    string
		channel string
		want    map[string]any
	}{
		{"email inbox", "Channel::Email", map[string]any{
			"dry_run": true, "conversation_id": 42.0, "private": false,
			"to_emails":  []any{"sender@example.com"},
			"cc_emails":  []any{"boss@example.com", "teammate@example.com"},
			"bcc_emails": []any{},
		}},
		{"other inbox type", "Channel::WebWidget", map[string]any{
			"dry_run": true, "conversation_id": 42.0, "private": false,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &replyServer{channel: tt.channel, contactEmail: testContactEmail, messages: incomingWithCC}
			app := s.app(t, false)
			app.Printer.Format = "json"
			out, err := runReply(app, &ConvReplyCmd{ID: 42, Text: "hi", DryRun: true})
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("output is not JSON: %v\n%s", err, out)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("output = %v, want %v", got, tt.want)
			}
			if len(s.sent) != 0 {
				t.Errorf("sent %v, want nothing", s.sent)
			}
		})
	}
}

// Senders control these addresses, so they must not reach the terminal raw.
func TestReplyOutputStripsTerminalControls(t *testing.T) {
	s := &replyServer{channel: "Channel::Email", contactEmail: testContactEmail,
		messages: `[{"id": 1, "message_type": 0, "content_attributes": {"email": {"from": ["\u001b[2Jsender@example.com"]}}}]`}
	app := s.app(t, false)
	out, err := runReply(app, &ConvReplyCmd{ID: 42, Text: "hi", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("output %q contains an escape sequence", out)
	}
}

func TestReplyFlagParsing(t *testing.T) {
	parse := func(t *testing.T, flags ...string) (ConvReplyCmd, error) {
		t.Helper()
		var cli CLI
		parser, err := kong.New(&cli, kong.Vars{"version": "test"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = parser.Parse(append([]string{"conv", "reply", "42", "hi"}, flags...))
		return cli.Conv.Reply, err
	}

	t.Run("splits, trims and repeats", func(t *testing.T) {
		got, err := parse(t, "--to", "a@example.com, b@example.com", "--to=c@example.com", "--cc", "d@example.com", "--bcc", "e@example.com", "--dry-run")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.To, emailsFlag{"a@example.com", "b@example.com", "c@example.com"}) {
			t.Errorf("To = %q", got.To)
		}
		if !slices.Equal(got.CC, emailsFlag{"d@example.com"}) || !slices.Equal(got.BCC, emailsFlag{"e@example.com"}) || !got.DryRun {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("no flags", func(t *testing.T) {
		got, err := parse(t)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.To)+len(got.CC)+len(got.BCC) != 0 || got.DryRun {
			t.Errorf("got %+v, want no recipients", got)
		}
	})

	// An unset shell variable must not turn into a reply to everyone.
	for _, flag := range []string{"--to=", "--cc= ", "--bcc=,"} {
		t.Run("rejects empty "+flag, func(t *testing.T) {
			if _, err := parse(t, flag); err == nil || !strings.Contains(err.Error(), "needs at least one email") {
				t.Errorf("error = %v, want an empty list error", err)
			}
		})
	}
	t.Run("rejects an empty separate value", func(t *testing.T) {
		if _, err := parse(t, "--to", ""); err == nil {
			t.Error("want an error for an empty value")
		}
	})
}
