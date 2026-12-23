package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/chatwoot/cli/internal/output"
	"github.com/chatwoot/cli/internal/sdk"
)

const (
	pngBytes = "\x89PNG\x0D\x0A\x1A\x0Arest"
	mp4Bytes = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomavc1"
)

type sentUpload struct{ name, contentType string }

// uploadServer records uploads and answers with a URL ending in the file name.
// It rejects any file named rejected.png.
func uploadServer(t *testing.T) (*sdk.Client, *[]sentUpload) {
	t.Helper()
	sent := &[]sentUpload{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/accounts/1/upload" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_, header, err := r.FormFile("attachment")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			return
		}
		if header.Filename == "rejected.png" {
			http.Error(w, "Retry later", http.StatusTooManyRequests)
			return
		}
		*sent = append(*sent, sentUpload{header.Filename, header.Header.Get("Content-Type")})
		_ = json.NewEncoder(w).Encode(map[string]string{
			"file_url": "https://example.test/blobs/" + url.PathEscape(header.Filename),
			"blob_id":  "blob-" + header.Filename,
		})
	}))
	t.Cleanup(server.Close)
	return sdk.NewClient(server.URL, "token", 1), sent
}

func writeTestFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func runUpload(client *sdk.Client, format string, quiet bool, files ...string) (string, error) {
	var out bytes.Buffer
	printer := output.NewPrinter(format, true, quiet)
	printer.Writer = &out
	err := (&HCUploadCmd{Files: files}).Run(&App{Client: client, Printer: printer})
	return out.String(), err
}

func TestHCUploadParsesSeveralFiles(t *testing.T) {
	var cli CLI
	parser, err := kong.New(&cli, kong.Vars{"version": "test"})
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	if _, err := parser.Parse([]string{"hc", "upload", "a.png", "b.mp4", "-o", "json"}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := cli.HelpCenter.Upload.Files; !slices.Equal(got, []string{"a.png", "b.mp4"}) {
		t.Fatalf("files = %v", got)
	}
	if _, err := parser.Parse([]string{"hc", "upload"}); err == nil {
		t.Fatal("upload without a file should fail")
	}
}

func TestHCUploadPrintsMarkdown(t *testing.T) {
	client, sent := uploadServer(t)

	out, err := runUpload(client, "text", false,
		writeTestFile(t, "login page.png", pngBytes),
		writeTestFile(t, "Demo.MP4", mp4Bytes),
	)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "![login page](https://example.test/blobs/login%20page.png)\n" +
		"[Demo.mp4](https://example.test/blobs/Demo.mp4)\n"
	if out != want {
		t.Fatalf("output =\n%s\nwant\n%s", out, want)
	}
	// The help center only shows a player for URLs ending in lowercase .mp4.
	wantSent := []sentUpload{{"login page.png", "image/png"}, {"Demo.mp4", "video/mp4"}}
	if len(*sent) != 2 || (*sent)[0] != wantSent[0] || (*sent)[1] != wantSent[1] {
		t.Fatalf("sent = %v, want %v", *sent, wantSent)
	}
}

func TestHCUploadFormats(t *testing.T) {
	client, _ := uploadServer(t)
	path := writeTestFile(t, "a.png", pngBytes)

	out, err := runUpload(client, "json", false, path)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	var got []map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	want := map[string]string{
		"file":     path,
		"file_url": "https://example.test/blobs/a.png",
		"blob_id":  "blob-a.png",
		"markdown": "![a](https://example.test/blobs/a.png)",
	}
	if len(got) != 1 || len(got[0]) != len(want) {
		t.Fatalf("json = %v, want [%v]", got, want)
	}
	for key, value := range want {
		if got[0][key] != value {
			t.Errorf("%s = %q, want %q", key, got[0][key], value)
		}
	}

	out, err = runUpload(client, "json", true, path)
	if err != nil || out != "https://example.test/blobs/a.png\n" {
		t.Fatalf("quiet = %q, %v", out, err)
	}

	out, err = runUpload(client, "csv", false, path)
	if err != nil || !strings.HasPrefix(out, "URL,File,Blob ID,Markdown\nhttps://example.test/blobs/a.png,") {
		t.Fatalf("csv = %q, %v", out, err)
	}
}

func TestHCUploadChecksEveryFileBeforeUploading(t *testing.T) {
	good := writeTestFile(t, "good.png", pngBytes)
	tooBig := func(name, head string, size int64) string {
		path := writeTestFile(t, name, head)
		if err := os.Truncate(path, size); err != nil {
			t.Fatalf("Truncate: %v", err)
		}
		return path
	}
	cases := map[string]struct{ path, want string }{
		"missing file":     {filepath.Join(t.TempDir(), "nope.png"), "no such file"},
		"folder":           {t.TempDir(), "is not a file"},
		"empty":            {writeTestFile(t, "empty.png", ""), "can't be uploaded"},
		"svg":              {writeTestFile(t, "logo.svg", "<svg></svg>"), "can't be uploaded"},
		"text named png":   {writeTestFile(t, "secrets.png", "password"), "can't be uploaded"},
		"text named mp4":   {writeTestFile(t, "notes.mp4", "just some notes"), "can't be uploaded"},
		"mp4 named mov":    {writeTestFile(t, "clip.mov", mp4Bytes), "can't be uploaded"},
		"image over limit": {tooBig("big.png", pngBytes, 4<<20+1), "images can be up to 4 MB"},
		"video over limit": {tooBig("big.mp4", mp4Bytes, 40<<20+1), "videos can be up to 40 MB"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			client, sent := uploadServer(t)
			out, err := runUpload(client, "text", false, good, tc.path)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if out != "" || len(*sent) != 0 {
				t.Fatalf("nothing should be uploaded, got %v and output %q", *sent, out)
			}
		})
	}
}

func TestHCUploadAcceptsFilesAtTheLimit(t *testing.T) {
	client, _ := uploadServer(t)
	path := writeTestFile(t, "edge.png", pngBytes)
	if err := os.Truncate(path, 4<<20); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	if _, err := runUpload(client, "text", false, path); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// Uploads can't be undone, so the ones that worked must still be reported.
func TestHCUploadReportsFinishedFilesWhenOneFails(t *testing.T) {
	client, _ := uploadServer(t)
	files := []string{
		writeTestFile(t, "a.png", pngBytes),
		writeTestFile(t, "rejected.png", pngBytes),
		writeTestFile(t, "c.png", pngBytes),
	}

	out, err := runUpload(client, "json", false, files...)
	if err == nil || !strings.Contains(err.Error(), "uploaded 1 of 3 files") ||
		!strings.Contains(err.Error(), "rejected.png") || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v", err)
	}
	var got []uploadedFile
	if jsonErr := json.Unmarshal([]byte(out), &got); jsonErr != nil || len(got) != 1 || got[0].File != files[0] {
		t.Fatalf("output = %q (%v)", out, jsonErr)
	}

	out, err = runUpload(client, "json", false, files[1])
	if err == nil || out != "" {
		t.Fatalf("a failed upload printed %q, err %v", out, err)
	}
}

func TestMediaMarkdownEscapesNames(t *testing.T) {
	image := mediaFile{name: `a [draft] (1).png`, contentType: "image/png"}
	got := image.markdown("https://example.test/a%20[draft]%20(1).png")
	want := `![a \[draft\] (1)](https://example.test/a%20[draft]%20%281%29.png)`
	if got != want {
		t.Fatalf("markdown = %s, want %s", got, want)
	}
}
