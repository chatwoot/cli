package sdk

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
)

// The TestReplyRecipients tests mirror test/email.test.ts in chatwoot/utils, which covers the
// getRecipients helper the dashboard uses. Keep the names and cases in sync.

const (
	conversationContact = "contact@example.com"
	inboxEmail          = "inbox@example.com"
	forwardToEmail      = "forwardto@example.com"
)

// emailFields holds the recipient lists of a test email. A field left out is
// an empty list, and nullList sends null.
type emailFields struct {
	from, to, cc, bcc []string
}

var nullList = []string{"<null>"}

func jsonList(list []string) any {
	if slices.Equal(list, nullList) {
		return nil
	}
	if list == nil {
		return []string{}
	}
	return list
}

// decodeMessage builds the message from JSON, so its content attributes have
// the same types as a real API response.
func decodeMessage(t *testing.T, payload map[string]any) *Message {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	return &msg
}

func createIncomingEmail(t *testing.T, f emailFields) *Message {
	t.Helper()
	return decodeMessage(t, map[string]any{
		"message_type": 0,
		"content_attributes": map[string]any{
			"email": map[string]any{
				"from": jsonList(f.from),
				"to":   jsonList(f.to),
				"cc":   jsonList(f.cc),
				"bcc":  jsonList(f.bcc),
			},
		},
	})
}

func createOutgoingEmail(t *testing.T, f emailFields) *Message {
	t.Helper()
	return decodeMessage(t, map[string]any{
		"message_type": 1,
		"content_attributes": map[string]any{
			"to_emails":  jsonList(f.to),
			"cc_emails":  jsonList(f.cc),
			"bcc_emails": jsonList(f.bcc),
		},
	})
}

func getRecipients(lastEmail *Message) Recipients {
	return ReplyRecipients(lastEmail, conversationContact, inboxEmail, forwardToEmail)
}

func assertEqual(t *testing.T, field string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", field, got, want)
	}
}

func assertContains(t *testing.T, field string, got []string, want ...string) {
	t.Helper()
	for _, email := range want {
		if !slices.Contains(got, email) {
			t.Errorf("%s = %q, want it to contain %q", field, got, email)
		}
	}
}

func assertNotContains(t *testing.T, field string, got []string, unwanted string) {
	t.Helper()
	if slices.Contains(got, unwanted) {
		t.Errorf("%s = %q, want it not to contain %q", field, got, unwanted)
	}
}

func TestReplyRecipients_NoLastEmail(t *testing.T) {
	// null and undefined are both nil in Go.
	t.Run("should return empty arrays when lastEmail is nil", func(t *testing.T) {
		result := getRecipients(nil)
		assertEqual(t, "to", result.To, nil)
		assertEqual(t, "cc", result.CC, nil)
		assertEqual(t, "bcc", result.BCC, nil)
	})

	// The TypeScript test passes {}, which the helper treats as outgoing. In
	// Go an unset message type is 0 (incoming), so the type is set here.
	t.Run("should return empty arrays when lastEmail does not have content attributes", func(t *testing.T) {
		result := getRecipients(&Message{MessageType: 1})
		assertEqual(t, "to", result.To, nil)
		assertEqual(t, "cc", result.CC, nil)
		assertEqual(t, "bcc", result.BCC, nil)
	})
}

func TestReplyRecipients_IncomingEmail(t *testing.T) {
	t.Run("Single Recipient/should add the sender to the to field", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}}))
		assertEqual(t, "to", result.To, []string{"sender@example.com"})
	})

	t.Run("Multiple Recipients/should add all senders to the to field", func(t *testing.T) {
		fromEmails := []string{"sender1@example.com", "sender2@example.com"}
		result := getRecipients(createIncomingEmail(t, emailFields{from: fromEmails}))
		assertEqual(t, "to", result.To, fromEmails)
	})

	t.Run("Conversation Contact Handling/should NOT add conversationContact to cc if they sent the last email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{conversationContact}}))
		assertEqual(t, "cc", result.CC, nil)
	})

	t.Run("Conversation Contact Handling/should add conversationContact to cc if they did NOT send the last email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}}))
		assertContains(t, "cc", result.CC, conversationContact)
	})

	t.Run("CC Recipients/should add emails in the cc field to the cc array", func(t *testing.T) {
		ccEmails := []string{"cc1@example.com", "cc2@example.com"}
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, cc: ccEmails}))
		assertContains(t, "cc", result.CC, ccEmails...)
	})

	t.Run("To Recipients/should add other to recipients to cc, excluding the inbox email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{conversationContact},
			to:   []string{inboxEmail, "teammate@example.com"},
		}))
		assertEqual(t, "to", result.To, []string{conversationContact})
		assertEqual(t, "cc", result.CC, []string{"teammate@example.com"})
	})

	t.Run("To Recipients/should exclude the inbox email from cc regardless of case", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{conversationContact},
			to:   []string{"INBOX@EXAMPLE.COM"},
		}))
		assertEqual(t, "cc", result.CC, nil)
	})

	t.Run("To Recipients/should not add the sender to cc when they are also in to", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{"sender@example.com"},
			to:   []string{inboxEmail, "sender@example.com"},
		}))
		assertEqual(t, "to", result.To, []string{"sender@example.com"})
		assertEqual(t, "cc", result.CC, []string{conversationContact})
	})

	t.Run("BCC Recipients/should add emails in the bcc field to the bcc array", func(t *testing.T) {
		bccEmails := []string{"bcc1@example.com", "bcc2@example.com"}
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, bcc: bccEmails}))
		assertContains(t, "bcc", result.BCC, bccEmails...)
	})

	t.Run("BCC Recipients/should remove conversationContact from bcc if present", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{"sender@example.com"},
			bcc:  []string{"bcc1@example.com", conversationContact},
		}))
		assertNotContains(t, "bcc", result.BCC, conversationContact)
	})

	t.Run("From is Null/should not error when from is null", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: nullList}))
		assertEqual(t, "to", result.To, nil)
	})
}

func TestReplyRecipients_OutgoingEmail(t *testing.T) {
	t.Run("Single Recipient/should add the recipient to the to field", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}}))
		assertEqual(t, "to", result.To, []string{"recipient@example.com"})
		assertEqual(t, "cc", result.CC, nil)
		assertEqual(t, "bcc", result.BCC, nil)
	})

	t.Run("Multiple Recipients/should add all recipients to the to field", func(t *testing.T) {
		toEmails := []string{"recipient1@example.com", "recipient2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{to: toEmails}))
		assertEqual(t, "to", result.To, toEmails)
	})

	t.Run("CC Recipients/should add emails in the cc_emails field to the cc array", func(t *testing.T) {
		ccEmails := []string{"cc1@example.com", "cc2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}, cc: ccEmails}))
		assertContains(t, "cc", result.CC, ccEmails...)
	})

	t.Run("BCC Recipients/should add emails in the bcc_emails field to the bcc array", func(t *testing.T) {
		bccEmails := []string{"bcc1@example.com", "bcc2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}, bcc: bccEmails}))
		assertContains(t, "bcc", result.BCC, bccEmails...)
	})

	t.Run("BCC Recipients/should remove conversationContact from bcc if present", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{
			to:  []string{"recipient@example.com"},
			bcc: []string{"bcc1@example.com", conversationContact},
		}))
		assertNotContains(t, "bcc", result.BCC, conversationContact)
	})

	t.Run("To is Null/should reply to current contact", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: nullList}))
		assertEqual(t, "to", result.To, []string{conversationContact})
		assertEqual(t, "cc", result.CC, nil)
	})
}

func TestReplyRecipients_EmailFiltering(t *testing.T) {
	const replyUUIDEmail = "reply+12345678-1234-1234-1234-1234567890ab@example.com"
	tests := []struct {
		name  string
		email string
	}{
		{"should remove inboxEmail from cc", inboxEmail},
		{"should remove forwardToEmail from cc", forwardToEmail},
		{"should remove emails matching the reply UUID pattern from cc", replyUUIDEmail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getRecipients(createIncomingEmail(t, emailFields{
				from: []string{"sender@example.com"},
				cc:   []string{tt.email, "other@example.com"},
			}))
			assertNotContains(t, "cc", result.CC, tt.email)
		})
	}
}

func TestReplyRecipients_Deduplication(t *testing.T) {
	duplicates := []string{"duplicate@example.com", "duplicate@example.com"}

	t.Run("should deduplicate emails in the to field", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: duplicates}))
		assertEqual(t, "to", result.To, []string{"duplicate@example.com"})
	})

	t.Run("should deduplicate emails in the cc field", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, cc: duplicates}))
		assertEqual(t, "to", result.To, []string{"sender@example.com"})
		assertEqual(t, "cc", result.CC, []string{"duplicate@example.com", "contact@example.com"})
	})

	t.Run("should deduplicate emails in the bcc field", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, bcc: duplicates}))
		assertEqual(t, "bcc", result.BCC, []string{"duplicate@example.com"})
	})
}

func TestReplyRecipients_ComplexScenarios(t *testing.T) {
	t.Run("should handle multiple recipients, conversationContact, inboxEmail, and forwardToEmail correctly", func(t *testing.T) {
		toEmails := []string{"recipient1@example.com", "recipient2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{
			to:  toEmails,
			cc:  []string{conversationContact, inboxEmail, "cc1@example.com"},
			bcc: []string{forwardToEmail, "bcc1@example.com", conversationContact},
		}))
		assertEqual(t, "to", result.To, toEmails)
		assertContains(t, "cc", result.CC, "cc1@example.com", conversationContact)
		assertNotContains(t, "cc", result.CC, inboxEmail)
		assertEqual(t, "bcc", result.BCC, []string{"bcc1@example.com"})
	})
}

// These cases are not in the TypeScript tests. getRecipients in chatwoot/utils
// still compares BCC addresses by exact case.
func TestReplyRecipients_BCCIgnoresCase(t *testing.T) {
	bcc := []string{"INBOX@EXAMPLE.COM", "ForwardTo@Example.com", "Contact@Example.com", "Other@Example.com"}
	want := []string{"Other@Example.com"}

	t.Run("incoming email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, bcc: bcc}))
		assertEqual(t, "bcc", result.BCC, want)
	})

	t.Run("outgoing email", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}, bcc: bcc}))
		assertEqual(t, "bcc", result.BCC, want)
	})
}

// This case is not in the TypeScript tests. A contact without an email must
// not add a blank recipient.
func TestReplyRecipients_ContactWithoutEmail(t *testing.T) {
	incoming := createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}})
	result := ReplyRecipients(incoming, "", inboxEmail, forwardToEmail)
	assertEqual(t, "to", result.To, []string{"sender@example.com"})
	assertEqual(t, "cc", result.CC, nil)

	outgoing := createOutgoingEmail(t, emailFields{to: nullList})
	assertEqual(t, "to", ReplyRecipients(outgoing, "", inboxEmail, forwardToEmail).To, nil)
}

const messagesPageSize = 20

// newMessagesClient serves messages the way Chatwoot does: the latest 20
// before the given ID, oldest first. It records the before value of each call.
func newMessagesClient(t *testing.T, messages []map[string]any) (*Client, *[]string) {
	t.Helper()
	calls := &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/accounts/1/conversations/42/messages" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		before := r.URL.Query().Get("before")
		*calls = append(*calls, before)

		page := []map[string]any{}
		for _, msg := range messages {
			if limit, err := strconv.Atoi(before); err != nil || msg["id"].(int) < limit {
				page = append(page, msg)
			}
		}
		page = page[max(0, len(page)-messagesPageSize):]
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{}, "payload": page})
	}))
	t.Cleanup(server.Close)
	return NewClient(server.URL, "token", 1), calls
}

func incomingPayload(id int, from string) map[string]any {
	return map[string]any{
		"id":                 id,
		"message_type":       0,
		"content_attributes": map[string]any{"email": map[string]any{"from": []string{from}}},
	}
}

func outgoingPayload(id int, attrs map[string]any) map[string]any {
	return map[string]any{"id": id, "message_type": 1, "content_attributes": attrs}
}

func activityPayload(id int) map[string]any {
	return map[string]any{"id": id, "message_type": 2, "content_attributes": map[string]any{}}
}

func TestLastEmail(t *testing.T) {
	sent := map[string]any{"to_emails": []string{"sender@example.com"}}
	note := outgoingPayload(2, sent)
	note["private"] = true
	template := outgoingPayload(2, sent)
	template["message_type"] = 3

	tests := []struct {
		name     string
		messages []map[string]any
		wantID   int // 0 means no email
	}{
		{"no messages", nil, 0},
		{"incoming email", []map[string]any{incomingPayload(1, "a@example.com"), incomingPayload(2, "b@example.com")}, 2},
		{"outgoing email", []map[string]any{incomingPayload(1, "a@example.com"), outgoingPayload(2, sent)}, 2},
		{"outgoing email with only cc", []map[string]any{
			incomingPayload(1, "a@example.com"),
			outgoingPayload(2, map[string]any{"to_emails": []string{}, "cc_emails": []string{"cc@example.com"}}),
		}, 2},
		{"outgoing email with only bcc", []map[string]any{
			incomingPayload(1, "a@example.com"),
			outgoingPayload(2, map[string]any{"to_emails": []string{}, "bcc_emails": []string{"bcc@example.com"}}),
		}, 2},
		{"skips private notes", []map[string]any{incomingPayload(1, "a@example.com"), note}, 1},
		{"skips activity messages", []map[string]any{incomingPayload(1, "a@example.com"), activityPayload(2)}, 1},
		{"skips template messages", []map[string]any{incomingPayload(1, "a@example.com"), template}, 1},
		{"skips forwarded messages", []map[string]any{
			incomingPayload(1, "a@example.com"),
			outgoingPayload(2, map[string]any{"to_emails": []string{"vendor@example.com"}, "forwarded_message_id": 1}),
		}, 1},
		{"skips outgoing messages without recipients", []map[string]any{
			incomingPayload(1, "a@example.com"),
			outgoingPayload(2, map[string]any{"to_emails": []string{}, "cc_emails": []string{}, "bcc_emails": []string{}}),
		}, 1},
		{"skips deleted incoming emails", []map[string]any{
			incomingPayload(1, "a@example.com"),
			{"id": 2, "message_type": 0, "content_attributes": map[string]any{"deleted": true}},
		}, 1},
		{"only messages without recipients", []map[string]any{outgoingPayload(1, map[string]any{}), activityPayload(2)}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newMessagesClient(t, tt.messages)
			got, err := client.Messages(42).LastEmail()
			if err != nil {
				t.Fatal(err)
			}
			gotID := 0
			if got != nil {
				gotID = got.ID
			}
			if gotID != tt.wantID {
				t.Errorf("LastEmail() = message %d, want %d", gotID, tt.wantID)
			}
		})
	}
}

func TestLastEmail_Paging(t *testing.T) {
	messages := []map[string]any{incomingPayload(100, "a@example.com")}
	for id := 101; id <= 145; id++ {
		messages = append(messages, activityPayload(id))
	}

	t.Run("pages back until it finds an email", func(t *testing.T) {
		client, calls := newMessagesClient(t, messages)
		got, err := client.Messages(42).LastEmail()
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || got.ID != 100 {
			t.Errorf("LastEmail() = %+v, want message 100", got)
		}
		assertEqual(t, "before", *calls, []string{"", "126", "106"})
	})

	t.Run("stops on the page that has an email", func(t *testing.T) {
		client, calls := newMessagesClient(t, append(slices.Clone(messages), incomingPayload(146, "b@example.com")))
		if _, err := client.Messages(42).LastEmail(); err != nil {
			t.Fatal(err)
		}
		assertEqual(t, "before", *calls, []string{""})
	})

	t.Run("stops at the start of the conversation", func(t *testing.T) {
		client, calls := newMessagesClient(t, messages[1:])
		got, err := client.Messages(42).LastEmail()
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Errorf("LastEmail() = message %d, want none", got.ID)
		}
		assertEqual(t, "before", *calls, []string{"", "126", "106", "101"})
	})
}

func TestLastEmail_ReturnsAPIErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	if _, err := NewClient(server.URL, "token", 1).Messages(42).LastEmail(); err == nil {
		t.Error("LastEmail() returned no error for a failed request")
	}
}

// A server or proxy that sends the wrong page must not keep LastEmail paging.
func TestLastEmail_StopsWhenPagingMakesNoProgress(t *testing.T) {
	const maxCalls = 5

	tests := []struct {
		name      string
		messageID int
		wantCalls []string
	}{
		{"server ignores before", 100, []string{"", "100"}},
		{"message ID is zero", 0, []string{""}},
		{"message ID is negative", -1, []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Query().Get("before"))
				page := []map[string]any{activityPayload(tt.messageID)}
				// An empty page ends the loop, so a missing guard fails the test instead of hanging it.
				if len(calls) >= maxCalls {
					page = nil
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{}, "payload": page})
			}))
			t.Cleanup(server.Close)

			if _, err := NewClient(server.URL, "token", 1).Messages(42).LastEmail(); err == nil {
				t.Error("LastEmail() returned no error when paging made no progress")
			}
			assertEqual(t, "before", calls, tt.wantCalls)
		})
	}
}
