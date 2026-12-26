package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const newBinary = "new program"

// newSource serves a release like GitHub does. corrupt changes the archive
// after its checksum is written.
func newSource(t *testing.T, version string, corrupt bool) Source {
	t.Helper()
	archive, err := archiveName(version, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	data := buildArchive(t, archive)
	checksums := fmt.Sprintf("%x  other.tar.gz\n%x  %s\n", sha256.Sum256(nil), sha256.Sum256(data), archive)
	if corrupt {
		data = append(data, 0)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/v"+version, http.StatusFound)
	})
	mux.HandleFunc("/releases/download/v"+version+"/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(checksums))
	})
	mux.HandleFunc("/releases/download/v"+version+"/"+archive, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(data)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return Source{URL: server.URL}
}

func buildArchive(t *testing.T, archive string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if strings.HasSuffix(archive, ".zip") {
		w := zip.NewWriter(&buf)
		for name, content := range map[string]string{"README.md": "readme", "chatwoot.exe": newBinary} {
			f, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for name, content := range map[string]string{"README.md": "readme", "chatwoot": newBinary} {
		header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))}
		if err := w.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeExecutable(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "chatwoot")
	if err := os.WriteFile(exe, []byte("old program"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestLatest(t *testing.T) {
	latest, err := newSource(t, "0.9.0", false).Latest(context.Background())
	if err != nil || latest != "0.9.0" {
		t.Fatalf("Latest() = %q, %v, want 0.9.0", latest, err)
	}
}

func TestLatestFailsWithoutARelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// GitHub redirects to the releases page when there is no release.
		if r.URL.Path == "/releases/latest" {
			http.Redirect(w, r, "/releases", http.StatusFound)
		}
	}))
	defer server.Close()
	if latest, err := (Source{URL: server.URL}).Latest(context.Background()); err == nil {
		t.Fatalf("Latest() = %q, want an error", latest)
	}
}

func TestInstallReplacesExecutable(t *testing.T) {
	exe := writeExecutable(t)
	if err := newSource(t, "0.9.0", false).Install(context.Background(), "0.9.0", exe); err != nil {
		t.Fatalf("Install: %v", err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != newBinary {
		t.Fatalf("executable = %q, %v, want %q", got, err, newBinary)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %v, want 0755", info.Mode().Perm())
	}
}

func TestInstallKeepsExecutableOnFailure(t *testing.T) {
	cases := map[string]struct {
		corrupt bool
		version string
		wantErr string
	}{
		"checksum mismatch": {corrupt: true, version: "0.9.0", wantErr: "does not match"},
		"missing release":   {version: "9.9.9", wantErr: "404"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			exe := writeExecutable(t)
			err := newSource(t, "0.9.0", tc.corrupt).Install(context.Background(), tc.version, exe)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Install error = %v, want %q", err, tc.wantErr)
			}
			if got, _ := os.ReadFile(exe); string(got) != "old program" {
				t.Fatalf("executable changed to %q", got)
			}
			files, err := os.ReadDir(filepath.Dir(exe))
			if err != nil || len(files) != 1 {
				t.Fatalf("files left behind: %v, %v", files, err)
			}
		})
	}
}

func TestVerifyChecksumNeedsAnEntry(t *testing.T) {
	if err := verifyChecksum([]byte("abc  other.tar.gz\n"), "chatwoot.tar.gz", nil); err == nil {
		t.Fatal("expected an error for an archive that is not listed")
	}
}

func TestExtractBinary(t *testing.T) {
	for _, archive := range []string{"a.tar.gz", "a.zip"} {
		got, err := extractBinary(archive, buildArchive(t, archive))
		if err != nil || string(got) != newBinary {
			t.Errorf("%s: got %q, %v", archive, got, err)
		}
	}
}

func TestArchiveName(t *testing.T) {
	cases := []struct{ goos, goarch, want string }{
		{"darwin", "arm64", "chatwoot_0.8.2_Darwin_arm64.tar.gz"},
		{"darwin", "amd64", "chatwoot_0.8.2_Darwin_x86_64.tar.gz"},
		{"linux", "arm64", "chatwoot_0.8.2_Linux_arm64.tar.gz"},
		{"linux", "amd64", "chatwoot_0.8.2_Linux_x86_64.tar.gz"},
		{"windows", "arm64", "chatwoot_0.8.2_Windows_arm64.zip"},
		{"windows", "amd64", "chatwoot_0.8.2_Windows_x86_64.zip"},
	}
	for _, tc := range cases {
		if got, err := archiveName("0.8.2", tc.goos, tc.goarch); err != nil || got != tc.want {
			t.Errorf("%s/%s: got %q, %v, want %q", tc.goos, tc.goarch, got, err, tc.want)
		}
	}
	if _, err := archiveName("0.8.2", "freebsd", "amd64"); err == nil {
		t.Error("expected an error for a platform without a release")
	}
}

func TestVersions(t *testing.T) {
	newer := []struct {
		latest, current string
		want            bool
	}{
		{"0.10.0", "0.9.0", true},
		{"v0.9.1", "0.9.0", true},
		{"0.9.0", "v0.9.0", false},
		{"0.8.2", "0.9.0", false},
		{"0.9.0", "0.9.0-next", true},
		{"", "0.9.0", false},
	}
	for _, tc := range newer {
		if got := IsNewer(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
	for version, want := range map[string]bool{"0.8.2": true, "v0.8.2": true, "dev": false, "": false} {
		if got := IsRelease(version); got != want {
			t.Errorf("IsRelease(%q) = %v, want %v", version, got, want)
		}
	}
}
