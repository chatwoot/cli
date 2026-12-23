package output

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"pgregory.net/rapid"
)

func drawPrintableString(t *rapid.T, label string) string {
	return rapid.Custom(func(t *rapid.T) string {
		n := rapid.IntRange(0, 40).Draw(t, "len")
		var b strings.Builder
		for range n {
			r := rapid.RuneFrom([]rune("abcXYZ0123 -=+@,.\"'é日本語\n")).Draw(t, "r")
			b.WriteRune(r)
		}
		return b.String()
	}).Draw(t, label)
}

func drawMixedControlString(t *rapid.T, label string) string {
	parts := rapid.SliceOfN(rapid.OneOf(
		rapid.String(),
		rapid.Just("\x1b"),
		rapid.Just("\x1b[31m"),
		rapid.Just("\x1b[0;1;38;5;196m"),
		rapid.Just("\x1b[unterminated"),
		rapid.Just("\x1b]8;;https://example.test\x07"),
		rapid.Just("\x1b]52;c;Zm9v\x1b\\"),
		rapid.Just("\x1bPdcs\x1b\\"),
		rapid.Just("\x1b^pm\x07"),
		rapid.Just("\x1b_apc\x1b\\"),
		rapid.Just("\x1bXsos\x07"),
		rapid.Just("\x1bM"),
		rapid.Just("\r\n\t\b\x00\x7f\u0085\u009b"),
		rapid.Just(string([]byte{0xff, 0xfe, 'a'})),
	), 0, 12).Draw(t, label)
	return strings.Join(parts, "")
}

func assertSanitized(t interface{ Fatalf(string, ...any) }, input, out string) {
	if !utf8.ValidString(out) {
		t.Fatalf("SanitizeText(%q) produced invalid UTF-8: %q", input, out)
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Fatalf("SanitizeText(%q) left ESC byte in output: %q", input, out)
	}
	for _, r := range out {
		if unicode.IsControl(r) {
			t.Fatalf("SanitizeText(%q) left control rune %U in output: %q", input, r, out)
		}
	}
	if again := SanitizeText(out); again != out {
		t.Fatalf("SanitizeText not idempotent:\nfirst:  %q\nsecond: %q", out, again)
	}
}

func TestSanitizeTextProperties(t *testing.T) {
	t.Run("arbitrary bytes", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			raw := rapid.SliceOf(rapid.Byte()).Draw(t, "raw")
			s := string(raw)
			assertSanitized(t, s, SanitizeText(s))
		})
	})

	t.Run("mixed ansi and control sequences", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			s := drawMixedControlString(t, "s")
			assertSanitized(t, s, SanitizeText(s))
		})
	})

	t.Run("printable-only strings unchanged", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			s := rapid.String().Filter(func(s string) bool {
				if !utf8.ValidString(s) {
					return false
				}
				for _, r := range s {
					if r == 0x1b || unicode.IsControl(r) {
						return false
					}
				}
				return true
			}).Draw(t, "printable")
			if got := SanitizeText(s); got != s {
				t.Fatalf("SanitizeText(%q) = %q, want unchanged", s, got)
			}
		})
	})
}

func drawUniqueHeaders(t *rapid.T) []string {
	n := rapid.IntRange(1, 5).Draw(t, "cols")
	seen := make(map[string]bool, n)
	headers := make([]string, 0, n)
	for len(headers) < n {
		h := rapid.StringMatching(`[A-Za-z][A-Za-z0-9]{0,7}`).Draw(t, "header")
		if !seen[h] {
			seen[h] = true
			headers = append(headers, h)
		}
	}
	return headers
}

func TestEscapeCSVFormulaAndPrintTableProperties(t *testing.T) {
	t.Run("escapeCSVFormula", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			s := rapid.OneOf(
				rapid.String(),
				rapid.Map(rapid.String(), func(rest string) string {
					prefixes := []string{"=", "+", "-", "@", ""}
					return prefixes[len(rest)%len(prefixes)] + rest
				}),
			).Draw(t, "s")
			got := escapeCSVFormula(s)
			if got != "" && strings.ContainsRune("=+-@", rune(got[0])) {
				t.Fatalf("escapeCSVFormula(%q) = %q still starts with formula prefix", s, got)
			}
			if s == "" || !strings.ContainsRune("=+-@", rune(s[0])) {
				if got != s {
					t.Fatalf("escapeCSVFormula(%q) = %q, want unchanged", s, got)
				}
			}
		})
	})

	t.Run("PrintTable formats", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			headers := drawUniqueHeaders(t)
			numRows := rapid.IntRange(0, 10).Draw(t, "numRows")
			rows := make([][]string, numRows)
			for i := range rows {
				row := make([]string, len(headers))
				for j := range row {
					row[j] = drawPrintableString(t, "cell")
				}
				rows[i] = row
			}

			// CSV mode
			var csvBuf bytes.Buffer
			cp := NewPrinter("csv", true, false)
			cp.Writer = &csvBuf
			cp.PrintTable(headers, rows)

			// Go's encoding/csv.Reader skips blank lines, which is how a
			// single-column row containing "" serializes.
			wantCSVRows := make([][]string, 0, len(rows))
			for _, row := range rows {
				if len(headers) == 1 && row[0] == "" {
					continue
				}
				wantCSVRows = append(wantCSVRows, row)
			}

			records, err := csv.NewReader(strings.NewReader(csvBuf.String())).ReadAll()
			if err != nil {
				t.Fatalf("csv read error: %v\nraw:\n%s", err, csvBuf.String())
			}
			if len(records) != 1+len(wantCSVRows) {
				t.Fatalf("csv record count = %d, want %d", len(records), 1+len(wantCSVRows))
			}
			for j, h := range headers {
				if records[0][j] != h {
					t.Fatalf("csv header[%d] = %q, want %q", j, records[0][j], h)
				}
			}
			for i, row := range wantCSVRows {
				for j, cell := range row {
					want := escapeCSVFormula(cell)
					if records[1+i][j] != want {
						t.Fatalf("csv row[%d][%d] = %q, want %q", i, j, records[1+i][j], want)
					}
				}
			}

			// JSON mode
			var jsonBuf bytes.Buffer
			jp := NewPrinter("json", true, false)
			jp.Writer = &jsonBuf
			jp.PrintTable(headers, rows)

			var decoded []map[string]string
			if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil {
				t.Fatalf("json decode error: %v\nraw:\n%s", err, jsonBuf.String())
			}
			if len(decoded) != len(rows) {
				t.Fatalf("json row count = %d, want %d", len(decoded), len(rows))
			}
			for i, row := range rows {
				for j, h := range headers {
					if decoded[i][h] != row[j] {
						t.Fatalf("json row[%d][%q] = %q, want %q", i, h, decoded[i][h], row[j])
					}
				}
			}

			// Quiet mode
			var quietBuf bytes.Buffer
			qp := NewPrinter("text", true, true)
			qp.Writer = &quietBuf
			qp.PrintTable(headers, rows)

			if len(rows) == 0 {
				if quietBuf.Len() != 0 {
					t.Fatalf("quiet output for 0 rows = %q, want empty", quietBuf.String())
				}
			} else {
				raw := quietBuf.String()
				if !strings.HasSuffix(raw, "\n") {
					t.Fatalf("quiet output missing trailing newline: %q", raw)
				}
				lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
				if len(lines) != len(rows) {
					t.Fatalf("quiet line count = %d, want %d", len(lines), len(rows))
				}
				for i, line := range lines {
					want := SanitizeText(rows[i][0])
					if line != want {
						t.Fatalf("quiet line[%d] = %q, want %q", i, line, want)
					}
				}
			}
		})
	})

	t.Run("PrintTable text mode strips controls", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			headers := drawUniqueHeaders(t)
			numRows := rapid.IntRange(0, 8).Draw(t, "numRows")
			rows := make([][]string, numRows)
			for i := range rows {
				row := make([]string, len(headers))
				for j := range row {
					row[j] = drawMixedControlString(t, "cell")
				}
				rows[i] = row
			}

			var buf bytes.Buffer
			p := NewPrinter("text", true, false)
			p.Writer = &buf
			p.PrintTable(headers, rows)

			out := buf.String()
			if strings.ContainsRune(out, 0x1b) {
				t.Fatalf("text table output contained ESC: %q", out)
			}
			for _, r := range out {
				if unicode.IsControl(r) && r != '\n' {
					t.Fatalf("text table output contained control rune %U: %q", r, out)
				}
			}
		})
	})
}

func FuzzSanitizeText(f *testing.F) {
	seeds := []string{
		"",
		"plain ascii",
		"hello\x1b[31mworld\x1b[0m",
		"link\x1b]8;;https://example.test\x07text\x1b]8;;\x07",
		"osc-st\x1b]52;c;Zm9v\x1b\\done",
		"dcs\x1bPsome\x1b\\end",
		"trailing\x1b",
		"unterminated\x1b[1;2",
		"ctrl\x00\r\n\t\b\x7f\u0085\u009b",
		string([]byte{0xff, 0xfe, 'a', 0x80}),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		assertSanitized(t, s, SanitizeText(s))
	})
}
