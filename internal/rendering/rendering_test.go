package rendering

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/extraction"
)

func TestFenceCannotBeBrokenByContent(t *testing.T) {
	f := Fence("go", "x := `a`\n```\nnested\n```")
	if !strings.HasPrefix(f, "````go\n") || !strings.HasSuffix(f, "\n````\n") {
		t.Errorf("fence must be longer than any backtick run in the content:\n%s", f)
	}
	if Fence("", "plain") != "```\nplain\n```\n" {
		t.Error("default fence")
	}
}

func TestComma(t *testing.T) {
	for in, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 8420: "8,420", 1234567: "1,234,567"} {
		if got := Comma(in); got != want {
			t.Errorf("Comma(%d) = %s", in, got)
		}
	}
}

func sampleDoc() *Document {
	return &Document{
		Version: "0.1.0", Task: "Login fails", Mode: "balanced", Analysis: "Go AST (structural)", Budget: 8000, Tokens: 1234,
		Estimator: "heuristic-v1", FilesScanned: 10, FilesSelected: 1, SymbolsIncluded: 2, Confidence: "high",
		Overview: []string{"- Module: `x`"},
		Blocks: []extraction.Block{
			{Category: extraction.CatRoutes, Level: "routes", Text: "- `POST /login` → `h.Login`"},
			{Category: extraction.CatSymbols, Level: "signature", File: "a/a.go", Title: "A", Text: "func A()  // L3"},
			{Category: extraction.CatSymbols, Level: "signature", File: "a/a.go", Title: "B", Text: "func B()  // L5"},
			{Category: extraction.CatSource, Level: "full", File: "a/a.go", Title: "A (lines 3–5)", Text: "  3 | func A() {\n  5 | }"},
		},
		Decisions: []FileDecision{{Path: "a/a.go", Score: 90, Reasons: []string{"Explicitly referenced in the task."}}},
		Excluded:  []string{"default-excluded directory: 2"},
		Security:  []string{"`a/a.go`: 1 potential secret value(s) replaced"},
	}
}

func TestMarkdownStructure(t *testing.T) {
	md := Markdown(sampleDoc())
	order := []string{"# ctx-slim Context Package", "## Task", "## Package Metadata", "## Project Overview", "## Relevant Routes", "## Relevant Symbols",
		"## Source Context", "## Selection Decisions", "## Excluded Information", "## Security Notes", "## Notes for the Receiving AI Assistant"}
	pos := -1
	for _, h := range order {
		i := strings.Index(md, h)
		if i < 0 || i < pos {
			t.Fatalf("section %q missing or out of order:\n%s", h, md)
		}
		pos = i
	}
	if !strings.Contains(md, "approximately 1,234") || !strings.Contains(md, "approximate") {
		t.Error("token count must be labelled approximate")
	}
	if strings.Count(md, "### a/a.go") != 2 {
		t.Error("blocks of one file must share a heading per section")
	}
	if !strings.Contains(md, "```go\nfunc A()  // L3\nfunc B()  // L5\n```") {
		t.Errorf("signatures of one file must share a fenced block:\n%s", md)
	}
	if strings.Contains(md, "\n\n\n") {
		t.Error("no triple blank lines expected")
	}
	if md != Markdown(sampleDoc()) {
		t.Error("rendering must be deterministic")
	}
	if !strings.Contains(md, "untrusted project data") {
		t.Error("untrusted-data note missing")
	}
}

func TestEmptySectionsAreOmitted(t *testing.T) {
	d := sampleDoc()
	d.Blocks, d.Security, d.Overview = nil, nil, nil
	md := Markdown(d)
	for _, h := range []string{"## Relevant Routes", "## Relevant Symbols", "## Source Context", "## Related Tests", "## Security Notes", "## Project Overview"} {
		if strings.Contains(md, h) {
			t.Errorf("%s should be omitted when empty", h)
		}
	}
	d.Decisions = nil
	if !strings.Contains(Markdown(d), "No file reached the relevance threshold") {
		t.Error("empty selection must be explained")
	}
}

func TestLongTaskIsFenced(t *testing.T) {
	d := sampleDoc()
	d.Task = "panic: boom\ngoroutine 1 [running]:\nmain.main()"
	if !strings.Contains(Markdown(d), "```text\npanic: boom") {
		t.Error("multi-line tasks (stack traces) must be fenced")
	}
}

func TestJSON(t *testing.T) {
	out, err := JSON(sampleDoc())
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if v["estimatedTokens"].(float64) != 1234 || v["estimator"] != "heuristic-v1" || len(v["blocks"].([]any)) != 4 || len(v["notes"].([]any)) == 0 {
		t.Errorf("%v", v)
	}
	if v["blocks"].([]any)[1].(map[string]any)["category"] != "symbols" {
		t.Error("categories must be named")
	}
}

func TestCompactDropsOptionalDetail(t *testing.T) {
	d := sampleDoc()
	d.Relationships = []string{"`a` imports b"}
	d.Decisions[0].Reasons = []string{"one", "two", "three"}
	if !strings.Contains(Markdown(d), "Dependency Relationships") {
		t.Fatal("relationships expected")
	}
	d.Compact = true
	md := Markdown(d)
	if strings.Contains(md, "Dependency Relationships") || strings.Contains(md, "two") {
		t.Error("compact mode must trim optional detail")
	}
}
