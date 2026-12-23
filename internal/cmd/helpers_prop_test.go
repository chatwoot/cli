package cmd

import (
	"net/textproto"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestNormalizeAPIPathProperties(t *testing.T) {
	t.Run("rejects absolute URLs", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			scheme := rapid.SampledFrom([]string{"http://", "https://", "ftp://"}).Draw(t, "scheme")
			host := rapid.StringMatching(`[a-z]{1,10}\.(example|test)`).Draw(t, "host")
			path := rapid.StringMatching(`(/[a-z0-9_-]{0,8}){0,3}`).Draw(t, "path")
			exact := rapid.Bool().Draw(t, "exact")

			if _, _, err := normalizeAPIPath(scheme+host+path, exact); err == nil {
				t.Fatalf("normalizeAPIPath accepted absolute URL %q (exact=%v)", scheme+host+path, exact)
			}
		})
	})

	t.Run("rejects whitespace-only paths", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			ws := rapid.StringMatching(`[ \t\r\n]{0,12}`).Draw(t, "ws")
			exact := rapid.Bool().Draw(t, "exact")
			if _, _, err := normalizeAPIPath(ws, exact); err == nil {
				t.Fatalf("normalizeAPIPath accepted whitespace path %q (exact=%v)", ws, exact)
			}
		})
	})

	t.Run("relative paths normalize consistently", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			leadSlash := rapid.Bool().Draw(t, "leadSlash")
			isAPI := rapid.Bool().Draw(t, "isAPI")
			tail := rapid.StringMatching(`[a-z0-9_-]{1,8}(/[a-z0-9_-]{1,8}){0,2}(\?[a-z]=[a-z0-9]+)?`).Draw(t, "tail")
			exact := rapid.Bool().Draw(t, "exact")

			raw := tail
			if isAPI {
				raw = "api/v1/" + raw
			}
			if leadSlash {
				raw = "/" + raw
			}

			got, scoped, err := normalizeAPIPath(raw, exact)
			if err != nil {
				t.Fatalf("normalizeAPIPath(%q, %v) unexpected error: %v", raw, exact, err)
			}
			if !strings.HasPrefix(got, "/") {
				t.Fatalf("normalized path %q does not start with '/'", got)
			}
			wantScoped := !exact && !strings.HasPrefix(got, "/api/")
			if scoped != wantScoped {
				t.Fatalf("normalizeAPIPath(%q, %v) accountScoped = %v, want %v", raw, exact, scoped, wantScoped)
			}
		})
	})
}

func TestParseAPIHeadersProperties(t *testing.T) {
	t.Run("rejects missing colon or blank name", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			bad := rapid.OneOf(
				rapid.StringMatching(`[^:]{0,20}`),
				rapid.Map(rapid.StringMatching(`[ \t]{0,6}`), func(ws string) string {
					return ws + ": value"
				}),
			).Draw(t, "bad")
			if _, err := parseAPIHeaders([]string{bad}); err == nil {
				t.Fatalf("parseAPIHeaders(%q) succeeded, want error", bad)
			}
		})
	})

	t.Run("canonicalizes names, trims, and preserves repeated order", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			n := rapid.IntRange(0, 8).Draw(t, "count")
			args := make([]string, 0, n)
			want := make(map[string][]string)

			for range n {
				name := rapid.SampledFrom([]string{"x-custom", "X-Custom", "X-CUSTOM", "accept", "x-note"}).Draw(t, "name")
				val := rapid.StringMatching(`[A-Za-z0-9:/_.,=-]{0,16}`).Draw(t, "val")
				namePad := rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "namePad")
				valPad := rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "valPad")

				args = append(args, namePad+name+namePad+":"+valPad+val+valPad)
				canon := textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(name))
				want[canon] = append(want[canon], strings.TrimSpace(val))
			}

			got, err := parseAPIHeaders(args)
			if err != nil {
				t.Fatalf("parseAPIHeaders(%v) unexpected error: %v", args, err)
			}
			if len(got) != len(want) {
				t.Fatalf("header count = %d, want %d (got=%v want=%v)", len(got), len(want), got, want)
			}
			for k, wantVals := range want {
				if !slices.Equal(got[k], wantVals) {
					t.Fatalf("header %q = %q, want %q", k, got[k], wantVals)
				}
			}
		})
	})
}

func TestMediaFileMarkdownProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		nameChars := []rune("abc123 []\\`*<()>-_.é日")
		nameLen := rapid.IntRange(1, 24).Draw(t, "nameLen")
		var nb strings.Builder
		for range nameLen {
			nb.WriteRune(rapid.RuneFrom(nameChars).Draw(t, "nc"))
		}
		ext := rapid.SampledFrom([]string{"", ".png", ".jpg", ".mp4", ".MP4"}).Draw(t, "ext")
		name := nb.String() + ext

		urlChars := []rune("abc123/()_-?=%&")
		urlLen := rapid.IntRange(1, 24).Draw(t, "urlLen")
		var ub strings.Builder
		ub.WriteString("https://example.test/")
		for range urlLen {
			ub.WriteRune(rapid.RuneFrom(urlChars).Draw(t, "uc"))
		}
		fileURL := ub.String()

		contentType := rapid.SampledFrom([]string{"image/png", "image/jpeg", "image/gif", "image/webp", videoType}).Draw(t, "contentType")
		f := mediaFile{name: name, contentType: contentType}
		got := f.markdown(fileURL)

		if contentType == videoType {
			if !strings.HasPrefix(got, "[") || strings.HasPrefix(got, "![") {
				t.Fatalf("video markdown = %q, want plain link starting with '['", got)
			}
		} else {
			if !strings.HasPrefix(got, "![") {
				t.Fatalf("image markdown = %q, want image syntax starting with '!['", got)
			}
		}
		if !strings.HasSuffix(got, ")") {
			t.Fatalf("markdown = %q does not end with ')'", got)
		}
		idx := strings.LastIndex(got, "](")
		if idx == -1 {
			t.Fatalf("markdown = %q missing '](' separator", got)
		}
		renderedURL := got[idx+2 : len(got)-1]
		if strings.ContainsAny(renderedURL, "()") {
			t.Fatalf("markdown URL %q contains unescaped parentheses (full=%q)", renderedURL, got)
		}
	})
}
