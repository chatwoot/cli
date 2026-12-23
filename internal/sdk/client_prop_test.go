package sdk

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"pgregory.net/rapid"
)

type jsonFixtureBuilder struct {
	nextSentinel int
	sentinels    []string
}

func (b *jsonFixtureBuilder) newSentinel() string {
	b.nextSentinel++
	s := fmt.Sprintf("SECRET_SENTINEL_%d", b.nextSentinel)
	b.sentinels = append(b.sentinels, s)
	return s
}

func drawRandomCase(t *rapid.T, s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 'a' && r <= 'z' && rapid.Bool().Draw(t, "upper") {
			b.WriteRune(r - ('a' - 'A'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func drawSensitiveKey(t *rapid.T) string {
	kind := rapid.IntRange(0, 8).Draw(t, "sensKind")
	var base string
	switch kind {
	case 0:
		base = "access_token"
	case 1:
		base = "api_access_token"
	case 2:
		base = "pubsub_token"
	case 3:
		base = "hmac_identifier"
	case 4:
		base = rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "prefix") + "_token"
	case 5:
		base = rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "prefix") + "_secret"
	case 6:
		base = rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "prefix") + "_key"
	case 7:
		base = "hmac_" + rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "suffix")
	default:
		base = rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "prefix") + "_hmac_" + rapid.StringMatching(`[a-z]{1,6}`).Draw(t, "suffix")
	}
	return drawRandomCase(t, base)
}

func drawSafeKey(t *rapid.T) string {
	return rapid.SampledFrom([]string{"id", "name", "email", "status", "content", "meta", "payload", "items"}).Draw(t, "safeKey")
}

// buildJSONPair constructs a JSON value and its expected post-redaction value.
func (b *jsonFixtureBuilder) buildJSONPair(t *rapid.T, depth int, insideSensitive bool) (in, want any) {
	if depth >= 4 {
		return b.buildScalarPair(t, insideSensitive)
	}
	switch rapid.IntRange(0, 3).Draw(t, "nodeKind") {
	case 0:
		return b.buildScalarPair(t, insideSensitive)
	case 1:
		n := rapid.IntRange(0, 4).Draw(t, "sliceLen")
		inSlice := make([]any, n)
		wantSlice := make([]any, n)
		for i := range n {
			inSlice[i], wantSlice[i] = b.buildJSONPair(t, depth+1, insideSensitive)
		}
		return inSlice, wantSlice
	default:
		n := rapid.IntRange(0, 5).Draw(t, "mapLen")
		inMap := make(map[string]any, n)
		wantMap := make(map[string]any, n)
		for range n {
			isSens := rapid.Bool().Draw(t, "isSens")
			var key string
			if isSens {
				key = drawSensitiveKey(t)
			} else {
				key = drawSafeKey(t)
			}
			// Avoid overwriting an existing key with a different expectation.
			if _, exists := inMap[key]; exists {
				continue
			}
			if isSens {
				var child any
				if depth < 3 && rapid.Bool().Draw(t, "nestedUnderSens") {
					child, _ = b.buildJSONPair(t, depth+1, true)
				} else {
					child = b.newSentinel()
				}
				inMap[key] = child
				wantMap[key] = "[REDACTED]"
			} else {
				cIn, cWant := b.buildJSONPair(t, depth+1, insideSensitive)
				inMap[key] = cIn
				wantMap[key] = cWant
			}
		}
		return inMap, wantMap
	}
}

func (b *jsonFixtureBuilder) buildScalarPair(t *rapid.T, insideSensitive bool) (in, want any) {
	switch rapid.IntRange(0, 3).Draw(t, "scalarKind") {
	case 0:
		var s string
		if insideSensitive {
			s = b.newSentinel()
		} else {
			s = "safe_" + rapid.StringMatching(`[a-z0-9]{0,12}`).Draw(t, "safeVal")
		}
		return s, s
	case 1:
		v := float64(rapid.IntRange(-1000, 1000).Draw(t, "num"))
		return v, v
	case 2:
		v := rapid.Bool().Draw(t, "bool")
		return v, v
	default:
		return nil, nil
	}
}

func TestRedactSensitiveJSONProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		builder := &jsonFixtureBuilder{}
		inVal, wantVal := builder.buildJSONPair(t, 0, false)
		body, err := json.Marshal(inVal)
		if err != nil {
			t.Fatalf("marshal input: %v", err)
		}

		out := redactSensitiveJSON(body)

		var gotVal any
		if err := json.Unmarshal([]byte(out), &gotVal); err != nil {
			t.Fatalf("redacted output is not valid JSON: %v\nout: %s", err, out)
		}
		for _, sentinel := range builder.sentinels {
			if strings.Contains(out, sentinel) {
				t.Fatalf("redacted output leaked sentinel %q:\nin:  %s\nout: %s", sentinel, string(body), out)
			}
		}
		if !reflect.DeepEqual(gotVal, wantVal) {
			t.Fatalf("redacted structure mismatch:\nin:   %s\ngot:  %#v\nwant: %#v", string(body), gotVal, wantVal)
		}
		if again := redactSensitiveJSON([]byte(out)); again != out {
			t.Fatalf("redactSensitiveJSON not idempotent:\nfirst:  %s\nsecond: %s", out, again)
		}
	})
}

func TestRedactSensitiveJSONNonJSONProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.SliceOf(rapid.Byte()).Draw(t, "raw")
		noise := rapid.SampledFrom([]string{
			"not-json:",
			"err\x1b[31m",
			"osc\x1b]52;c;Zm9v\x07",
			string([]byte{0xff, 0xfe}),
		}).Draw(t, "noise")
		input := append([]byte(noise), raw...)
		var probe any
		if json.Unmarshal(input, &probe) == nil {
			return
		}

		out := redactSensitiveJSON(input)
		if strings.ContainsRune(out, 0x1b) {
			t.Fatalf("non-JSON redaction left ESC byte: %q", out)
		}
		for _, r := range out {
			if unicode.IsControl(r) {
				t.Fatalf("non-JSON redaction left control rune %U: %q", r, out)
			}
		}
	})
}

func FuzzRedactSensitiveJSON(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"access_token":"secret","name":"ada"}`),
		[]byte(`{"payload":{"nested":{"webhook_secret":"s1","HMAC_KEY":"s2"}}}`),
		[]byte(`[{"api_access_token":{"deep_token":"s3"}},{"ok":true}]`),
		[]byte("not json\x1b[31m\x1b]52;c;Zm9v\x07"),
		[]byte{0xff, 0xfe, '{'},
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		out := redactSensitiveJSON(data)
		var probe any
		if json.Unmarshal(data, &probe) == nil {
			var got any
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("valid JSON input produced invalid JSON output: %v\nout: %s", err, out)
			}
			if again := redactSensitiveJSON([]byte(out)); again != out {
				t.Fatalf("redactSensitiveJSON not idempotent:\nfirst:  %s\nsecond: %s", out, again)
			}
			return
		}
		if strings.ContainsRune(out, 0x1b) {
			t.Fatalf("non-JSON output left ESC byte: %q", out)
		}
		for _, r := range out {
			if unicode.IsControl(r) {
				t.Fatalf("non-JSON output left control rune %U: %q", r, out)
			}
		}
	})
}
