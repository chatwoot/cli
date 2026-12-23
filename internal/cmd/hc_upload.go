package cmd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/chatwoot/cli/internal/output"
	"github.com/chatwoot/cli/internal/sdk"
)

// The article editor's upload rules. The upload endpoint enforces none of them.
const (
	maxImageMB = 4
	// maxVideoMB is Chatwoot's default. An instance can change it, but no
	// endpoint returns the setting for an account token.
	maxVideoMB = 40

	videoType = "video/mp4"
	videoExt  = ".mp4"
)

type HCUploadCmd struct {
	Files []string `arg:"" name:"file" help:"The images or videos to upload."`
}

func (c *HCUploadCmd) Help() string {
	return `Prints the Markdown for each file, ready to paste into an article. Put a
video's link on its own line, and the article shows a player.

You can upload PNG, JPEG, GIF, and WebP images up to 4 MB, and MP4 videos up
to 40 MB. With -q, it prints only the URLs.

Anyone with the link can open the file, even before you publish the article.
You can't delete it with the CLI.

Examples:
  chatwoot hc upload screenshot.png
  chatwoot hc upload step-1.png step-2.png demo.mp4
  chatwoot hc upload screenshot.png -o json`
}

// uploadedFile is one result in the -o json output.
type uploadedFile struct {
	File string `json:"file"`
	sdk.Upload
	Markdown string `json:"markdown"`
}

func (c *HCUploadCmd) Run(app *App) error {
	files := make([]mediaFile, 0, len(c.Files))
	for _, path := range c.Files {
		file, err := checkMedia(path)
		if err != nil {
			return err
		}
		files = append(files, file)
	}

	uploaded := make([]uploadedFile, 0, len(files))
	for _, file := range files {
		upload, err := file.upload(app.Client)
		if err != nil {
			// The finished uploads can't be undone, so report them too.
			printUploads(app.Printer, uploaded)
			return fmt.Errorf("uploaded %d of %d files, then %s failed: %w", len(uploaded), len(files), file.path, err)
		}
		uploaded = append(uploaded, uploadedFile{
			File:     file.path,
			Upload:   *upload,
			Markdown: file.markdown(upload.FileURL),
		})
	}
	printUploads(app.Printer, uploaded)
	return nil
}

func printUploads(printer *output.Printer, uploaded []uploadedFile) {
	if len(uploaded) == 0 {
		return
	}

	switch {
	case printer.Quiet || printer.Format == "csv":
		rows := make([][]string, 0, len(uploaded))
		for _, u := range uploaded {
			rows = append(rows, []string{u.FileURL, u.File, string(u.BlobID), u.Markdown})
		}
		printer.PrintTable([]string{"URL", "File", "Blob ID", "Markdown"}, rows)
	case printer.Format == "json":
		printer.PrintJSON(uploaded)
	default:
		for _, u := range uploaded {
			_, _ = fmt.Fprintln(printer.Writer, output.SanitizeText(u.Markdown))
		}
	}
}

// mediaFile is a local file that an article can show.
type mediaFile struct {
	path        string
	name        string
	contentType string
}

// checkMedia applies the article editor's rules to a local file.
func checkMedia(path string) (mediaFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return mediaFile{}, err
	}
	if !info.Mode().IsRegular() {
		return mediaFile{}, fmt.Errorf("%s is not a file", path)
	}

	contentType, err := mediaType(path)
	if err != nil {
		return mediaFile{}, err
	}

	name := filepath.Base(path)
	kind, maxMB := "images", int64(maxImageMB)
	switch contentType {
	case "":
		return mediaFile{}, fmt.Errorf("%s can't be uploaded: only PNG, JPEG, GIF, and WebP images and MP4 videos work in articles", path)
	case videoType:
		kind, maxMB = "videos", maxVideoMB
		// Articles only show a player for URLs that end in lowercase .mp4.
		name = strings.TrimSuffix(name, filepath.Ext(name)) + videoExt
	}
	if info.Size() > maxMB<<20 {
		return mediaFile{}, fmt.Errorf("%s is too big: %s can be up to %d MB", path, kind, maxMB)
	}
	return mediaFile{path: path, name: name, contentType: contentType}, nil
}

// mediaType reads the type from the file's content, so a wrongly named file is
// caught here. It returns "" for types that articles can't show.
func mediaType(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

	head := make([]byte, 512) // all that DetectContentType reads
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	head = head[:n]

	switch detected := http.DetectContentType(head); detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return detected, nil
	}
	// DetectContentType misses some MP4 brands. All of them have "ftyp" at byte
	// 4, but so do MOV and HEIC files, so the extension has to match too.
	if len(head) >= 8 && string(head[4:8]) == "ftyp" && strings.EqualFold(filepath.Ext(path), videoExt) {
		return videoType, nil
	}
	return "", nil
}

func (f mediaFile) upload(client *sdk.Client) (*sdk.Upload, error) {
	content, err := os.Open(f.path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = content.Close() }()
	return client.Uploads().Create(f.name, f.contentType, content)
}

var (
	markdownText = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, "`", "\\`", `*`, `\*`, `<`, `\<`)
	// A URL keeps the parentheses of the file name, and an unmatched one would
	// end the link early.
	markdownURL = strings.NewReplacer(`(`, `%28`, `)`, `%29`)
)

// markdown shows the file in an article. An image uses its file name as alt
// text. A video is a plain link, which the help center replaces with a player.
func (f mediaFile) markdown(fileURL string) string {
	fileURL = markdownURL.Replace(fileURL)
	if f.contentType == videoType {
		return fmt.Sprintf("[%s](%s)", markdownText.Replace(f.name), fileURL)
	}
	alt := strings.TrimSuffix(f.name, filepath.Ext(f.name))
	return fmt.Sprintf("![%s](%s)", markdownText.Replace(alt), fileURL)
}
