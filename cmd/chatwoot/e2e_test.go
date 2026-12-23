package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chatwoot/cli/internal/config"
	"github.com/chatwoot/cli/internal/lock"
	"github.com/rogpeppe/go-internal/testscript"
)

const (
	e2eToken      = "e2e-test-token"
	e2ePNGContent = "\x89PNG\r\n\x1a\nrest"
	e2eMP4Content = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomavc1"
)

func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"chatwoot":       main,
		"hold-conv-lock": holdConvLockMain,
	})
}

// holdConvLockMain acquires a conversation lock, creates readyFile, and waits
// for releaseFile before releasing the lock and exiting.
func holdConvLockMain() {
	if len(os.Args) != 6 {
		fmt.Fprintf(os.Stderr, "usage: hold-conv-lock <baseURL> <accountID> <convID> <readyFile> <releaseFile>\n")
		os.Exit(2)
	}
	baseURL := os.Args[1]
	accountID, err := strconv.Atoi(os.Args[2])
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid accountID %q: %v\n", os.Args[2], err)
		os.Exit(2)
	}
	id, err := strconv.Atoi(os.Args[3])
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid convID %q: %v\n", os.Args[3], err)
		os.Exit(2)
	}
	readyFile, releaseFile := os.Args[4], os.Args[5]

	sum := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", strings.TrimRight(baseURL, "/"), accountID)))
	scope := hex.EncodeToString(sum[:6])
	lk, err := lock.AcquireConversation(scope, id)
	if err != nil {
		fmt.Fprintf(os.Stderr, "AcquireConversation: %v\n", err)
		os.Exit(1)
	}
	defer lk.Release()

	if err := os.WriteFile(readyFile, []byte("locked\n"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "write readyFile: %v\n", err)
		os.Exit(1)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(releaseFile); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "timed out waiting for release file")
	os.Exit(1)
}

func TestE2E(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "testdata/script",
		Setup: func(env *testscript.Env) error {
			home := filepath.Join(env.WorkDir, "home")
			cfgDir := filepath.Join(home, ".chatwoot")
			if err := os.MkdirAll(cfgDir, 0o700); err != nil {
				return err
			}

			logPath := filepath.Join(env.WorkDir, "requests.log")
			server := newFakeChatwootServer(logPath)
			env.Defer(server.Close)

			cfgBody := fmt.Sprintf("version: 2\ndefault: acme\naccounts:\n  - name: acme\n    base_url: %s\n    id: 1\n    user_id: 7\n", server.URL)
			if err := os.WriteFile(filepath.Join(cfgDir, "config.yaml"), []byte(cfgBody), 0o600); err != nil {
				return err
			}

			env.Setenv("HOME", home)
			env.Setenv("USERPROFILE", home)
			env.Setenv("CHATWOOT_URL", server.URL)
			env.Setenv("CHATWOOT_LOG", logPath)
			env.Setenv(config.APIKeyEnv, e2eToken)
			return nil
		},
		Cmds: map[string]func(ts *testscript.TestScript, neg bool, args []string){
			"wait-file": cmdWaitFile,
			"mkmedia":   cmdMkMedia,
		},
	})
}

func cmdWaitFile(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: wait-file <path>")
	}
	path := ts.MkAbs(args[0])
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	ts.Fatalf("timed out waiting for file %s", args[0])
}

func cmdMkMedia(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 2 {
		ts.Fatalf("usage: mkmedia <png|mp4|invalid> <path>")
	}
	var content string
	switch args[0] {
	case "png":
		content = e2ePNGContent
	case "mp4":
		content = e2eMP4Content
	case "invalid":
		content = "not a media file"
	default:
		ts.Fatalf("unknown media kind %q", args[0])
	}
	if err := os.WriteFile(ts.MkAbs(args[1]), []byte(content), 0o600); err != nil {
		ts.Fatalf("write %s: %v", args[1], err)
	}
}

func newFakeChatwootServer(logPath string) *httptest.Server {
	var mu sync.Mutex
	appendLog := func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		line := r.Method + " " + r.URL.Path
		if r.URL.RawQuery != "" {
			line += "?" + r.URL.RawQuery
		}
		line += "\n"
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = f.WriteString(line)
		_ = f.Close()
	}

	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appendLog(r)

		if r.Header.Get("api-access-token") != e2eToken {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/profile":
			writeJSON(w, http.StatusOK, map[string]any{
				"id":                  7,
				"name":                "Ada Lovelace",
				"email":               "ada@example.com",
				"role":                "agent",
				"availability_status": "online",
				"accounts":            []map[string]any{{"id": 1, "name": "Acme"}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts/1/conversations":
			writeJSON(w, http.StatusOK, map[string]any{
				"data": map[string]any{
					"meta": map[string]any{
						"all_count":        2,
						"assigned_count":   1,
						"unassigned_count": 1,
						"mine_count":       1,
					},
					"payload": []map[string]any{
						{
							"id":               123,
							"account_id":       1,
							"inbox_id":         5,
							"status":           "open",
							"last_activity_at": 1710000100,
							"labels":           []string{"vip"},
							"meta": map[string]any{
								"channel":  "Channel::Email",
								"sender":   map[string]any{"id": 9, "name": "Al\x1b[31mice\x1b[0m", "email": "contact@example.com"},
								"assignee": map[string]any{"id": 7, "name": "Ada Lovelace"},
							},
						},
						{
							"id":               124,
							"account_id":       1,
							"inbox_id":         6,
							"status":           "open",
							"last_activity_at": 1710000200,
							"labels":           []string{},
							"meta": map[string]any{
								"channel": "Channel::WebWidget",
								"sender":  map[string]any{"id": 10, "name": "=SUM(A1:A2)", "email": "formula@example.com"},
							},
						},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts/1/conversations/123":
			writeJSON(w, http.StatusOK, map[string]any{
				"id":               123,
				"account_id":       1,
				"inbox_id":         5,
				"status":           "open",
				"messages_count":   1,
				"created_at":       1710000000,
				"last_activity_at": 1710000100,
				"labels":           []string{"vip"},
				"meta": map[string]any{
					"channel": "Channel::Email",
					"sender":  map[string]any{"id": 9, "name": "Alice", "email": "contact@example.com"},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts/1/inboxes/5":
			writeJSON(w, http.StatusOK, map[string]any{
				"id":               5,
				"name":             "Support",
				"channel_type":     "Channel::Email",
				"email":            "support@example.com",
				"forward_to_email": "fwd@example.com",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts/1/conversations/123/messages":
			if r.URL.Query().Get("before") != "" {
				writeJSON(w, http.StatusOK, map[string]any{"meta": map[string]any{}, "payload": []any{}})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"meta": map[string]any{},
				"payload": []map[string]any{
					{
						"id":           500,
						"message_type": 0,
						"private":      false,
						"content_attributes": map[string]any{
							"email": map[string]any{
								"from": []string{"sender@example.com"},
								"to":   []string{"support@example.com", "teammate@example.com"},
								"cc":   []string{"cc@example.com"},
							},
						},
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/accounts/1/conversations/123/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"id":              901,
				"conversation_id": 123,
				"content":         body["content"],
				"message_type":    1,
				"private":         body["private"],
				"status":          "sent",
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/accounts/1/conversations/123/toggle_status":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"meta": map[string]any{},
				"payload": map[string]any{
					"success":         true,
					"current_status":  body["status"],
					"conversation_id": 123,
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/accounts/1/upload":
			_, header, err := r.FormFile("attachment")
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if header.Filename == "rejected.png" {
				http.Error(w, "Retry later", http.StatusTooManyRequests)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"file_url": "https://example.test/blobs/" + header.Filename,
				"blob_id":  "blob-" + header.Filename,
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/accounts/1/custom/echo":
			raw, _ := io.ReadAll(r.Body)
			var decoded any
			_ = json.Unmarshal(raw, &decoded)
			writeJSON(w, http.StatusOK, map[string]any{
				"method":   r.Method,
				"x_custom": r.Header.Get("X-Custom"),
				"body":     decoded,
			})

		default:
			http.Error(w, "unexpected request: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
}
