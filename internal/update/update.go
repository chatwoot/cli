// Package update finds new CLI releases on GitHub and installs them.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	maxDownloadBytes = 200 << 20
	maxRedirects     = 10
	releaseTagPath   = "/releases/tag/"
)

// Source is a GitHub repository page that has releases.
type Source struct {
	URL string
}

// GitHub is the repository that publishes the CLI.
var GitHub = Source{URL: "https://github.com/chatwoot/cli"}

// IsRelease reports whether version is a release version, not a dev build.
func IsRelease(version string) bool {
	return semver.IsValid(withV(version))
}

// IsNewer reports whether latest is a later version than current.
func IsNewer(latest, current string) bool {
	return semver.Compare(withV(latest), withV(current)) > 0
}

func withV(version string) string {
	return "v" + strings.TrimPrefix(version, "v")
}

// ReleaseURL is the page with the release notes for version.
func (s Source) ReleaseURL(version string) string {
	return s.URL + releaseTagPath + withV(version)
}

// Latest returns the newest version, without a "v". It reads the tag from the
// redirect of the latest release page, because the GitHub API limits requests
// per IP address.
func (s Source) Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.URL+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		if strings.Contains(req.URL.Path, releaseTagPath) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	_, tag, found := strings.Cut(resp.Header.Get("Location"), releaseTagPath)
	if !found || !semver.IsValid(tag) {
		return "", fmt.Errorf("GitHub did not return a latest release (%s)", resp.Status)
	}
	return strings.TrimPrefix(tag, "v"), nil
}

// Install downloads version for this platform, verifies its checksum, and
// replaces the program at exe with it.
func (s Source) Install(ctx context.Context, version, exe string) error {
	archive, err := archiveName(version, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	base := s.URL + "/releases/download/" + withV(version) + "/"
	checksums, err := download(ctx, base+"checksums.txt")
	if err != nil {
		return err
	}
	data, err := download(ctx, base+archive)
	if err != nil {
		return err
	}
	if err := verifyChecksum(checksums, archive, data); err != nil {
		return err
	}
	binary, err := extractBinary(archive, data)
	if err != nil {
		return fmt.Errorf("read %s: %w", archive, err)
	}
	return replaceExecutable(exe, binary)
}

// archiveName must match the archive names in .goreleaser.yml.
func archiveName(version, goos, goarch string) (string, error) {
	osName, okOS := map[string]string{"darwin": "Darwin", "linux": "Linux", "windows": "Windows"}[goos]
	arch, okArch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[goarch]
	if !okOS || !okArch {
		return "", fmt.Errorf("there is no release for %s/%s", goos, goarch)
	}
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("chatwoot_%s_%s_%s.%s", version, osName, arch, ext), nil
}

func download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	data, err := readLimited(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	return data, nil
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDownloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDownloadBytes {
		return nil, errors.New("file is too large")
	}
	return data, nil
}

func verifyChecksum(checksums []byte, archive string, data []byte) error {
	sum := sha256.Sum256(data)
	for line := range strings.Lines(string(checksums)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != archive {
			continue
		}
		if fields[0] != hex.EncodeToString(sum[:]) {
			return fmt.Errorf("checksum of %s does not match", archive)
		}
		return nil
	}
	return fmt.Errorf("%s is not in checksums.txt", archive)
}

func extractBinary(archive string, data []byte) ([]byte, error) {
	if strings.HasSuffix(archive, ".zip") {
		return extractZip(data, "chatwoot.exe")
	}
	return extractTarGz(data, "chatwoot")
}

func extractTarGz(data []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	files := tar.NewReader(gz)
	for {
		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("no %s in the archive", name)
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag == tar.TypeReg && path.Base(header.Name) == name {
			return readLimited(files)
		}
	}
}

func extractZip(data []byte, name string) ([]byte, error) {
	files, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, file := range files.File {
		if path.Base(file.Name) != name {
			continue
		}
		r, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer func() { _ = r.Close() }()
		return readLimited(r)
	}
	return nil, fmt.Errorf("no %s in the archive", name)
}

// replaceExecutable writes the new program next to exe and then renames it, so
// a failed write leaves the old program in place.
func replaceExecutable(exe string, binary []byte) (err error) {
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".chatwoot-update-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, err = tmp.Write(binary)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), info.Mode().Perm()); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Rename(tmp.Name(), exe)
	}

	// Windows can rename a running program but not overwrite or delete it, so
	// the old one stays as .old until the next update.
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		return errors.Join(err, os.Rename(old, exe))
	}
	return nil
}
