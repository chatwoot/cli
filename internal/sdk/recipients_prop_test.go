package sdk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func drawUUID(t *rapid.T) string {
	seg := func(n int) string {
		return rapid.StringMatching(fmt.Sprintf(`[0-9a-fA-F]{%d}`, n)).Draw(t, "hex")
	}
	return fmt.Sprintf("%s-%s-%s-%s-%s", seg(8), seg(4), seg(4), seg(4), seg(12))
}

func drawEmailPool(t *rapid.T) (pool []string, contact, inbox, forward string) {
	contact = rapid.SampledFrom([]string{"contact@example.com", "Contact@Example.com", ""}).Draw(t, "contact")
	inbox = rapid.SampledFrom([]string{"inbox@example.com", "INBOX@example.com", ""}).Draw(t, "inbox")
	forward = rapid.SampledFrom([]string{"forward@example.com", "FORWARD@EXAMPLE.COM", ""}).Draw(t, "forward")
	replyAddr := "reply+" + drawUUID(t) + "@example.com"

	pool = []string{
		"",
		"sender@example.com",
		"teammate@example.com",
		"other@example.com",
		"SENDER@example.com",
		"contact@example.com",
		"Contact@Example.com",
		"inbox@example.com",
		"INBOX@EXAMPLE.COM",
		"forward@example.com",
		"FORWARD@EXAMPLE.COM",
		replyAddr,
	}
	return pool, contact, inbox, forward
}

func drawEmailField(t *rapid.T, pool []string, label string) any {
	switch rapid.IntRange(0, 4).Draw(t, label+"_kind") {
	case 0:
		return nil
	case 1:
		return []string{}
	case 2:
		return rapid.SliceOfN(rapid.SampledFrom(pool), 0, 6).Draw(t, label)
	case 3:
		n := rapid.IntRange(1, 5).Draw(t, label+"_mixedLen")
		items := make([]any, n)
		for i := range n {
			switch rapid.IntRange(0, 3).Draw(t, "itemKind") {
			case 0:
				items[i] = rapid.SampledFrom(pool).Draw(t, "email")
			case 1:
				items[i] = nil
			case 2:
				items[i] = 42
			default:
				items[i] = true
			}
		}
		return items
	default:
		return "not-a-list"
	}
}

func decodePropMessage(t *rapid.T, payload map[string]any) *Message {
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal message: %v", err)
	}
	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal message: %v", err)
	}
	return &msg
}

func assertNoEmptyOrDup(t *rapid.T, field string, list []string) {
	seen := make(map[string]bool, len(list))
	for _, email := range list {
		if email == "" {
			t.Fatalf("%s contains empty string: %q", field, list)
		}
		if seen[email] {
			t.Fatalf("%s contains duplicate %q: %q", field, email, list)
		}
		seen[email] = true
	}
}

func TestReplyRecipientsProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pool, contact, inbox, forward := drawEmailPool(t)

		var msg *Message
		kind := rapid.IntRange(0, 3).Draw(t, "msgKind")
		switch kind {
		case 0:
			msg = nil
		case 1:
			emailObj := map[string]any{}
			for _, k := range []string{"from", "to", "cc", "bcc"} {
				if rapid.Bool().Draw(t, "has_"+k) {
					emailObj[k] = drawEmailField(t, pool, k)
				}
			}
			msg = decodePropMessage(t, map[string]any{
				"message_type":       messageTypeIncoming,
				"content_attributes": map[string]any{"email": emailObj},
			})
		case 2:
			attrs := map[string]any{}
			for _, k := range []string{"to_emails", "cc_emails", "bcc_emails"} {
				if rapid.Bool().Draw(t, "has_"+k) {
					attrs[k] = drawEmailField(t, pool, k)
				}
			}
			msg = decodePropMessage(t, map[string]any{
				"message_type":       messageTypeOutgoing,
				"content_attributes": attrs,
			})
		default:
			msg = &Message{MessageType: rapid.IntRange(0, 3).Draw(t, "emptyType")}
		}

		var snapshot *Message
		if msg != nil {
			raw, err := json.Marshal(msg)
			if err != nil {
				t.Fatalf("snapshot marshal: %v", err)
			}
			var cloned Message
			if err := json.Unmarshal(raw, &cloned); err != nil {
				t.Fatalf("snapshot unmarshal: %v", err)
			}
			snapshot = &cloned
		}

		got := ReplyRecipients(msg, contact, inbox, forward)

		// 1 & 2. No empty strings or duplicates in any field.
		assertNoEmptyOrDup(t, "To", got.To)
		assertNoEmptyOrDup(t, "CC", got.CC)
		assertNoEmptyOrDup(t, "BCC", got.BCC)

		// 3. CC is disjoint from To.
		for _, email := range got.CC {
			if slices.Contains(got.To, email) {
				t.Fatalf("CC contains %q which is already in To (%q)", email, got.To)
			}
			// 4. Loop prevention in CC.
			if strings.EqualFold(email, inbox) || strings.EqualFold(email, forward) || replyAddressPattern.MatchString(email) {
				t.Fatalf("CC leaked excluded address %q (inbox=%q forward=%q)", email, inbox, forward)
			}
		}

		// 5. Contact handling for incoming emails.
		if msg != nil && msg.MessageType == messageTypeIncoming {
			emailObj, _ := msg.ContentAttributes["email"].(map[string]interface{})
			from := emailList(emailObj["from"])
			isFromContact := slices.Contains(from, contact)
			if isFromContact {
				if slices.Contains(got.CC, contact) {
					t.Fatalf("CC contains contact %q even though contact sent the email", contact)
				}
			} else if contact != "" &&
				!strings.EqualFold(contact, inbox) &&
				!strings.EqualFold(contact, forward) &&
				!slices.Contains(got.To, contact) &&
				!replyAddressPattern.MatchString(contact) {
				if !slices.Contains(got.CC, contact) {
					t.Fatalf("CC %q missing conversation contact %q", got.CC, contact)
				}
			}
		}

		// 6. BCC leaves out the contact, the inbox's own addresses in any case,
		// and reply+<uuid>@ addresses.
		for _, email := range got.BCC {
			if strings.EqualFold(email, contact) || strings.EqualFold(email, inbox) || strings.EqualFold(email, forward) || replyAddressPattern.MatchString(email) {
				t.Fatalf("BCC leaked excluded address %q (contact=%q inbox=%q forward=%q)", email, contact, inbox, forward)
			}
		}

		// 7. Input message is not mutated.
		if !reflect.DeepEqual(msg, snapshot) {
			t.Fatalf("ReplyRecipients mutated lastEmail:\ngot:  %#v\nwant: %#v", msg, snapshot)
		}
	})
}

func drawTimelineMessage(t *rapid.T, id int) map[string]any {
	switch rapid.IntRange(0, 8).Draw(t, "tlKind") {
	case 0:
		return incomingPayload(id, "a@example.com")
	case 1:
		return outgoingPayload(id, map[string]any{"to_emails": []string{"b@example.com"}})
	case 2:
		return outgoingPayload(id, map[string]any{"cc_emails": []string{"c@example.com"}})
	case 3:
		return outgoingPayload(id, map[string]any{"bcc_emails": []string{"d@example.com"}})
	case 4:
		p := outgoingPayload(id, map[string]any{"to_emails": []string{"b@example.com"}})
		p["private"] = true
		return p
	case 5:
		return outgoingPayload(id, map[string]any{"to_emails": []string{"b@example.com"}, "forwarded_message_id": 1})
	case 6:
		return outgoingPayload(id, map[string]any{"to_emails": []string{}, "cc_emails": []string{}, "bcc_emails": []string{}})
	case 7:
		return activityPayload(id)
	default:
		p := outgoingPayload(id, map[string]any{"to_emails": []string{"b@example.com"}})
		p["message_type"] = 3
		return p
	}
}

func TestLastEmailPagingProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 65).Draw(t, "count")
		messages := make([]map[string]any, 0, n)
		id := 0
		for range n {
			id += rapid.IntRange(1, 10).Draw(t, "gap")
			messages = append(messages, drawTimelineMessage(t, id))
		}

		// Shuffle within each 20-message page from the end to simulate
		// timestamp order differing from ID order within a page.
		for end := len(messages); end > 0; end -= messagesPageSize {
			start := max(0, end-messagesPageSize)
			chunk := messages[start:end]
			if rapid.Bool().Draw(t, "shufflePage") {
				for i := len(chunk) - 1; i > 0; i-- {
					j := rapid.IntRange(0, i).Draw(t, "swapIdx")
					chunk[i], chunk[j] = chunk[j], chunk[i]
				}
			}
		}

		// Independent oracle: walk pages from the end and scan backward.
		wantID := 0
		for end := len(messages); end > 0 && wantID == 0; end -= messagesPageSize {
			start := max(0, end-messagesPageSize)
			for _, raw := range slices.Backward(messages[start:end]) {
				m := decodePropMessage(t, raw)
				if m.decidesRecipients() {
					wantID = m.ID
					break
				}
			}
		}

		var calls []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			before := r.URL.Query().Get("before")
			calls = append(calls, before)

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
		defer server.Close()

		got, err := NewClient(server.URL, "token", 1, WithHTTPClient(server.Client())).Messages(42).LastEmail()
		if err != nil {
			t.Fatalf("LastEmail() returned error: %v", err)
		}
		gotID := 0
		if got != nil {
			gotID = got.ID
		}
		if gotID != wantID {
			t.Fatalf("LastEmail() = %d, want %d (calls=%v)", gotID, wantID, calls)
		}

		maxCalls := (len(messages) / messagesPageSize) + 2
		if len(calls) > maxCalls {
			t.Fatalf("LastEmail() made %d calls (max %d): %v", len(calls), maxCalls, calls)
		}
		if len(calls) > 0 && calls[0] != "" {
			t.Fatalf("first call before = %q, want empty", calls[0])
		}
		prev := -1
		for i := 1; i < len(calls); i++ {
			cur, err := strconv.Atoi(calls[i])
			if err != nil {
				t.Fatalf("call[%d] before = %q is not an int", i, calls[i])
			}
			if prev != -1 && cur >= prev {
				t.Fatalf("before IDs did not strictly decrease: %v", calls)
			}
			prev = cur
		}
	})
}
