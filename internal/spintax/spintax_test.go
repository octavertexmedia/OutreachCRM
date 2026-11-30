package spintax

import (
	"strings"
	"testing"
)

func TestExpand(t *testing.T) {
	out := Expand("Hello {Alice|Bob}")
	if out != "Hello Alice" && out != "Hello Bob" {
		t.Fatalf("unexpected: %q", out)
	}
	out = Expand("no braces")
	if out != "no braces" {
		t.Fatalf("unexpected: %q", out)
	}
	out = Expand("{a|{b|c}}")
	if !strings.Contains("abc", out) || len(out) == 0 {
		t.Fatalf("unexpected nested: %q", out)
	}
}

func TestExpandKeepsMergeFieldsAndURLs(t *testing.T) {
	in := "{Hi|Hello} {{name}}, see https://revnext.in/a?x=1&y=2#z. {Thanks {{name}}|Cheers {{name}}}\nUnsubscribe: {{unsubscribe_url}}"
	for i := 0; i < 50; i++ {
		out := Expand(in)
		for _, want := range []string{"{{unsubscribe_url}}", "https://revnext.in/a?x=1&y=2#z", "{{name}}, see"} {
			if !strings.Contains(out, want) {
				t.Fatalf("lost %q: %q", want, out)
			}
		}
		if strings.Contains(out, "{Hi") || strings.Contains(out, "|") {
			t.Fatalf("spintax not expanded: %q", out)
		}
		if strings.Count(out, "{{name}}") != 2 {
			t.Fatalf("merge field inside option lost: %q", out)
		}
	}
}
