package main

import (
	"slices"
	"strconv"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/chatwoot/cli/internal/cmd"
	"pgregory.net/rapid"
)

func TestRewriteIDFirstGrammarProperties(t *testing.T) {
	allTokens := []string{
		"-q", "-v", "-o", "--dry-run",
		"conv", "conversation", "contact", "inbox", "label",
		"0", "1", "42", "123", "-1",
		"view", "messages", "reply", "resolve", "open", "pending", "snooze",
		"assign", "unassign", "priority", "conversations",
		"explode", "abc", "",
	}

	t.Run("arbitrary token slices", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			in := rapid.SliceOfN(rapid.SampledFrom(allTokens), 0, 10).Draw(t, "args")
			orig := slices.Clone(in)

			out := rewriteIDFirstGrammar(in)

			if !slices.Equal(in, orig) {
				t.Fatalf("rewriteIDFirstGrammar mutated input: got %v, want %v", in, orig)
			}
			if len(out) != len(in) {
				t.Fatalf("length changed: got %d, want %d", len(out), len(in))
			}

			sortedIn := slices.Clone(in)
			sortedOut := slices.Clone(out)
			slices.Sort(sortedIn)
			slices.Sort(sortedOut)
			if !slices.Equal(sortedOut, sortedIn) {
				t.Fatalf("token multiset changed:\nin:  %v\nout: %v", in, out)
			}

			again := rewriteIDFirstGrammar(out)
			if !slices.Equal(again, out) {
				t.Fatalf("rewriteIDFirstGrammar not idempotent:\nfirst:  %v\nsecond: %v", out, again)
			}
		})
	})

	t.Run("valid id-first commands always swap", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			flags := rapid.SliceOfN(rapid.SampledFrom([]string{"-q", "-v", "--no-color"}), 0, 3).Draw(t, "flags")
			noun := rapid.SampledFrom([]string{"conv", "conversation", "contact", "inbox"}).Draw(t, "noun")
			id := strconv.Itoa(rapid.IntRange(1, 99999).Draw(t, "id"))
			verb := rapid.SampledFrom(contextNouns[noun]).Draw(t, "verb")
			tail := rapid.SliceOfN(rapid.SampledFrom([]string{"hi", "--dry-run", "--private"}), 0, 4).Draw(t, "tail")

			in := slices.Concat(flags, []string{noun, id, verb}, tail)
			want := slices.Concat(flags, []string{noun, verb, id}, tail)
			got := rewriteIDFirstGrammar(in)
			if !slices.Equal(got, want) {
				t.Fatalf("rewriteIDFirstGrammar(%v) = %v, want %v", in, got, want)
			}
		})
	})
}

func TestIDFirstGrammarMatchesKongTree(t *testing.T) {
	var cli cmd.CLI
	parser, err := kong.New(&cli, kong.Vars{"version": "test"})
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}

	nodesByName := make(map[string]*kong.Node)
	for _, child := range parser.Model.Children {
		if child.Type == kong.CommandNode {
			nodesByName[child.Name] = child
		}
	}

	for noun, verbs := range contextNouns {
		lookup := noun
		if noun == "conversation" {
			lookup = "conv"
		}
		node, ok := nodesByName[lookup]
		if !ok {
			t.Fatalf("contextNouns key %q has no matching Kong command %q", noun, lookup)
		}

		kongVerbs := make(map[string]bool)
		for _, sub := range node.Children {
			if sub.Type == kong.CommandNode && !sub.Hidden {
				kongVerbs[sub.Name] = true
			}
		}

		listVerbs := make(map[string]bool, len(verbs))
		for _, v := range verbs {
			listVerbs[v] = true
			if !kongVerbs[v] {
				t.Errorf("contextNouns[%q] lists verb %q which is not a Kong subcommand of %q", noun, v, lookup)
			}
			sample := v + " <id>"
			if !helpVerbSwap.MatchString(sample) {
				t.Errorf("helpVerbSwap does not match %q for noun %q", sample, noun)
			}
		}
		for v := range kongVerbs {
			if !listVerbs[v] {
				t.Errorf("Kong subcommand %q %q is missing from contextNouns[%q]", lookup, v, noun)
			}
		}
	}
}
