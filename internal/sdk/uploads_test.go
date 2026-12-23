package sdk

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUploadSendsFileAsMultipart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/accounts/7/upload" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("api-access-token"); got != "token" {
			t.Errorf("api-access-token = %q", got)
		}
		file, header, err := r.FormFile("attachment")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			return
		}
		body, _ := io.ReadAll(file)
		if string(body) != "image bytes" {
			t.Errorf("body = %q", body)
		}
		if header.Filename != `my "shot" é.png` {
			t.Errorf("filename = %q", header.Filename)
		}
		if got := header.Header.Get("Content-Type"); got != "image/png" {
			t.Errorf("part Content-Type = %q", got)
		}
		_, _ = w.Write([]byte(`{"file_url":"https://example.test/shot.png","blob_id":"signed"}`))
	}))
	t.Cleanup(server.Close)

	upload, err := NewClient(server.URL, "token", 7).Uploads().
		Create(`my "shot" é.png`, "image/png", strings.NewReader("image bytes"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if upload.FileURL != "https://example.test/shot.png" || upload.BlobID != "signed" {
		t.Fatalf("upload = %#v", upload)
	}
}

// Chatwoot before v4.9.0 returns the blob ID as a number. Failing to read it
// would lose the URL of a file that is already stored.
func TestUploadReadsNumericBlobID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"file_url":"https://example.test/a.png","blob_key":"key","blob_id":12345678}`))
	}))
	t.Cleanup(server.Close)

	upload, err := NewClient(server.URL, "token", 7).Uploads().Create("a.png", "image/png", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if upload.FileURL != "https://example.test/a.png" || upload.BlobID != "12345678" {
		t.Fatalf("upload = %#v", upload)
	}
}

func TestUploadOutlastsTheUsualRequestTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte(`{"file_url":"https://example.test/a.png"}`))
	}))
	t.Cleanup(server.Close)

	httpClient := &http.Client{Timeout: 30 * time.Millisecond}
	client := NewClient(server.URL, "token", 7, WithHTTPClient(httpClient))
	if _, err := client.Uploads().Create("a.png", "image/png", strings.NewReader("x")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if httpClient.Timeout != 30*time.Millisecond {
		t.Fatalf("upload changed the timeout of other requests to %s", httpClient.Timeout)
	}
}

func TestUploadReturnsAPIErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Retry later", http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)

	_, err := NewClient(server.URL, "token", 7).Uploads().Create("a.png", "image/png", strings.NewReader("x"))
	if err == nil || !strings.Contains(err.Error(), "API error 429: Retry later") {
		t.Fatalf("err = %v", err)
	}
}
