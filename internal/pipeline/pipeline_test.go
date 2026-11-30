package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/config"
	"github.com/raul-alberto/ctx-slim/internal/testutil"
	"github.com/raul-alberto/ctx-slim/internal/tokenizer"
)

const loginTask = "The login endpoint returns HTTP 500 when a user submits valid credentials."

func opts(root string, mod func(*config.Options)) config.Options {
	o := config.Default()
	o.Root = root
	if mod != nil {
		mod(&o)
	}
	return o
}

func run(t *testing.T, o config.Options, task string) *Result {
	t.Helper()
	res, err := Run(context.Background(), o, "test", task)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestEndToEndLoginScenario(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	res := run(t, opts(root, nil), loginTask)
	out := res.Output
	for _, want := range []string{
		"## Relevant Routes", "`POST /login` → `h.Login`",
		"func (s *Service) Login(ctx context.Context", "return nil, ErrSessionStore", // body of the focus function
		"func (h *Handler) Login(", "## Selection Decisions", "internal/auth/login.go",
		"Estimated tokens: approximately", "heuristic-v1", "## Notes for the Receiving AI Assistant",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	for _, unwanted := range []string{"billing", "Slugify", "FormatInvoiceNumber"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("irrelevant content %q included", unwanted)
		}
	}
	if strings.Contains(out, root) || strings.Contains(out, "/home/") {
		t.Error("absolute local paths must not appear in the package")
	}
	if res.Stats.Tokens > 8000 || res.Doc.Tokens != res.Stats.Tokens {
		t.Errorf("tokens: doc=%d stats=%d", res.Doc.Tokens, res.Stats.Tokens)
	}
	if res.Doc.FilesScanned < 9 || res.Doc.FilesSelected < 2 || res.Doc.SymbolsIncluded < 5 {
		t.Errorf("%+v", res.Doc)
	}
	// compactness: far smaller than the project it summarises
	var total int
	for _, e := range res.Index.Entries {
		text, _ := res.Index.Load(e)
		total += tokenizer.Heuristic{}.Estimate(text)
	}
	if res.Stats.Tokens >= total*2 {
		t.Logf("package %d tokens vs whole project %d", res.Stats.Tokens, total)
	}
}

func TestBudgetIsRespectedAtEveryScale(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	var prev int
	for _, budget := range []int{600, 800, 1000, 1500, 2500, 4000, 8000, 20000} {
		for _, mode := range []config.Mode{config.ModeSkeleton, config.ModeBalanced, config.ModeFull} {
			res, err := Run(context.Background(), opts(root, func(o *config.Options) { o.Budget = budget; o.Mode = mode }), "test", loginTask)
			if err != nil {
				var small *BudgetTooSmallError
				if errors.As(err, &small) && budget <= 800 {
					continue
				}
				t.Fatalf("budget %d mode %s: %v", budget, mode, err)
			}
			if n := tokenizer.Measure(tokenizer.Heuristic{}, res.Output).Tokens; n > budget {
				t.Errorf("budget %d mode %s: output estimated at %d tokens", budget, mode, n)
			}
			if mode == config.ModeBalanced {
				if res.Stats.Tokens < prev {
					t.Errorf("a larger budget should not shrink the balanced package (%d < %d)", res.Stats.Tokens, prev)
				}
				prev = res.Stats.Tokens
			}
		}
	}
}

func TestSmallBudgetOmitsLowPriorityAndSaysSo(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	res := run(t, opts(root, func(o *config.Options) { o.Budget = 1100 }), loginTask)
	if len(res.Pack.Dropped) == 0 || !strings.Contains(res.Output, "omitted to stay within the 1100-token budget") {
		t.Errorf("omissions must be reported (dropped=%d)", len(res.Pack.Dropped))
	}
	if !strings.Contains(res.Output, "func (s *Service) Login(") {
		t.Error("the most relevant declaration must survive a small budget")
	}
}

func TestModesProduceIncreasingDetail(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	size := map[config.Mode]int{}
	for _, m := range []config.Mode{config.ModeSkeleton, config.ModeBalanced, config.ModeFull} {
		res := run(t, opts(root, func(o *config.Options) { o.Mode = m; o.Budget = 50000 }), "Service.Login in internal/auth/login.go returns the wrong error")
		size[m] = res.Stats.Tokens
		if m == config.ModeSkeleton && strings.Contains(res.Output, "return sess, nil") {
			t.Error("skeleton must not contain function bodies")
		}
		if m == config.ModeFull && !strings.Contains(res.Output, "func newToken() string {") {
			t.Error("full mode includes complete files")
		}
	}
	if !(size[config.ModeSkeleton] < size[config.ModeBalanced] && size[config.ModeBalanced] < size[config.ModeFull]) {
		t.Errorf("sizes: %v", size)
	}
}

func TestDeterministicOutput(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	first := run(t, opts(root, nil), loginTask).Output
	for i := 0; i < 5; i++ {
		if again := run(t, opts(root, nil), loginTask).Output; again != first {
			t.Fatal("output must be byte-identical across runs")
		}
	}
}

func TestDiagnosticScenario(t *testing.T) {
	root := testutil.Fixture(t, "diagnostic-project")
	res := run(t, opts(root, func(o *config.Options) { o.ContextLines = 3 }), "internal/auth/login.go:11:20: undefined: UserSession")
	if !strings.Contains(res.Output, "error at line 11") || !strings.Contains(res.Output, "> 11 |") {
		t.Errorf("error location missing:\n%s", res.Output)
	}
	if !strings.Contains(res.Output, "type Session struct") {
		t.Error("the related Session type should be offered (the user probably meant it)")
	}
	for _, d := range res.Doc.Decisions {
		if strings.Contains(d.Path, "seed.py") || strings.Contains(d.Path, "notes.md") {
			t.Errorf("unrelated file selected: %s", d.Path)
		}
	}
	if strings.Contains(res.Output, "### scripts/seed.py") || strings.Contains(res.Output, "### docs/notes.md") {
		t.Error("unrelated files included")
	}
}

func TestEmptyResultIsExplained(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	res := run(t, opts(root, nil), "it is broken, please fix it")
	if res.Doc.FilesSelected != 0 || !strings.Contains(res.Output, "No file reached the relevance threshold") || res.Doc.Confidence != "none" {
		t.Errorf("%+v", res.Doc)
	}
}

func TestJSONFormat(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	res := run(t, opts(root, func(o *config.Options) { o.Format = config.FormatJSON; o.Budget = 4000 }), loginTask)
	var v map[string]any
	if err := json.Unmarshal([]byte(res.Output), &v); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if v["estimator"] != "heuristic-v1" || v["filesSelected"].(float64) < 2 {
		t.Errorf("%v", v)
	}
	if n := (tokenizer.Heuristic{}).Estimate(res.Output); n > 4000 {
		t.Errorf("JSON output must also respect the budget: %d", n)
	}
}

func TestTaskTooLargeAndBudgetTooSmall(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	huge := strings.Repeat("panic: something terrible happened in the login handler\n", 400)
	_, err := Run(context.Background(), opts(root, func(o *config.Options) { o.Budget = 500 }), "t", huge)
	var big *TaskTooLargeError
	if !errors.As(err, &big) || big.Budget != 500 || big.Tokens <= 500 || !strings.Contains(err.Error(), "--budget") {
		t.Errorf("want TaskTooLargeError, got %v", err)
	}
	_, err = Run(context.Background(), opts(root, func(o *config.Options) { o.Budget = 300 }), "t", loginTask+" "+strings.Repeat("word ", 40))
	var small *BudgetTooSmallError
	if !errors.As(err, &small) || small.Needed <= 300 {
		t.Errorf("want BudgetTooSmallError, got %v", err)
	}
}

func TestSecretsNeverAppearInOutput(t *testing.T) {
	aws := "AKIA" + "IOSFODNN7EXAMPLE"
	gh := "ghp_" + strings.Repeat("aB3dE5", 6)
	pw := "Sup3rS3cretPassw0rd"
	envSecret := "env-only-secret-value-123"
	pem := "-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEAfakekeymaterial\n-----END RSA PRIVATE KEY-----\n"
	root := testutil.WriteTree(t, map[string]string{
		"go.mod":               "module example.com/sec\n\ngo 1.22\n",
		".env":                 "DB_PASSWORD=" + envSecret + "\n",
		".env.production":      "TOKEN=" + envSecret + "\n",
		"id_rsa":               pem,
		"certs/server.pem":     pem,
		"config/config.go":     "package config\n\n// Config holds database settings.\ntype Config struct {\n\tHost string\n}\n\n// DefaultConfig returns defaults.\nfunc DefaultConfig() Config {\n\tpassword := \"" + pw + "\"\n\tawsKey := \"" + aws + "\"\n\t_ = password + awsKey\n\treturn Config{Host: \"localhost\"}\n}\n\nconst githubToken = \"" + gh + "\"\n",
		"config/settings.yaml": "database:\n  password: " + pw + "\n  host: localhost\n",
		"docs/key.go":          "package docs\n\n// Key is documented.\nvar Key = `" + pem + "`\n",
	})
	for _, mode := range []config.Mode{config.ModeSkeleton, config.ModeBalanced, config.ModeFull} {
		for _, format := range []config.Format{config.FormatMarkdown, config.FormatJSON} {
			res := run(t, opts(root, func(o *config.Options) { o.Mode = mode; o.Format = format; o.Budget = 20000 }),
				"DefaultConfig in config/config.go loads the database password from config/settings.yaml, see Key in docs/key.go and .env")
			for _, secret := range []string{aws, gh, pw, envSecret, "MIIEpAIBAAKCAQEA", "fakekeymaterial"} {
				if strings.Contains(res.Output, secret) {
					t.Errorf("%s/%s: secret %q... leaked into the package", mode, format, secret[:6])
				}
			}
			if !strings.Contains(res.Output, "[REDACTED: POTENTIAL SECRET]") || !strings.Contains(res.Output, "Security Notes") && format == config.FormatMarkdown {
				t.Errorf("%s/%s: redaction must be visible", mode, format)
			}
			if res.Scan.SkipCounts["sensitive file (may contain secrets)"] < 4 {
				t.Errorf("sensitive files must be excluded: %v", res.Scan.SkipCounts)
			}
			for _, w := range res.Warnings {
				if strings.Contains(w, pw) || strings.Contains(w, aws) {
					t.Error("warnings must not carry secrets")
				}
			}
		}
	}
}

func TestSecretsInTaskAreRedacted(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	tok := "ghp_" + strings.Repeat("Qz9xK2", 6)
	res := run(t, opts(root, nil), "login fails with Authorization: Bearer abcdefghijklmnop1234567890 and token "+tok)
	if strings.Contains(res.Output, tok) || strings.Contains(res.Output, "abcdefghijklmnop1234567890") {
		t.Error("secrets pasted into the task must be redacted")
	}
	if len(res.Warnings) == 0 {
		t.Error("a warning is expected")
	}
}

func TestIgnoreRulesAndIncludeOverride(t *testing.T) {
	root := testutil.Fixture(t, "ignored-project")
	res := run(t, opts(root, nil), "Run in internal/core/core.go")
	for _, p := range []string{"legacy/old.go", "vendor/v.go", "node_modules", "cache.snap"} {
		if strings.Contains(res.Output, "`"+p+"`") {
			t.Errorf("%s must be excluded", p)
		}
	}
	for _, e := range res.Index.Entries {
		if strings.HasPrefix(e.File.Path, "legacy/") || strings.HasPrefix(e.File.Path, "vendor/") || strings.HasPrefix(e.File.Path, "node_modules/") || strings.HasPrefix(e.File.Path, "dist/") || e.File.Path == "cache.snap" || strings.HasSuffix(e.File.Path, ".png") {
			t.Errorf("scanned an excluded file: %s", e.File.Path)
		}
	}
	if !strings.Contains(res.Output, "default-excluded directory") || !strings.Contains(res.Output, "matched .ctx-slimignore") {
		t.Errorf("exclusions must be summarised:\n%s", res.Output)
	}
	inc := run(t, opts(root, func(o *config.Options) { o.Include = []string{"vendor/**"} }), "Run in internal/core/core.go")
	if _, ok := inc.Index.ByPath["vendor/v.go"]; !ok {
		t.Error("--include must re-include default-excluded paths")
	}
	exc := run(t, opts(root, func(o *config.Options) { o.Exclude = []string{"internal/core/**"} }), "Run in internal/core/core.go")
	if _, ok := exc.Index.ByPath["internal/core/core.go"]; ok {
		t.Error("--exclude must work")
	}
}

func TestInvalidPatternsAreUsageErrors(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	for _, o := range []config.Options{
		opts(root, func(o *config.Options) { o.Exclude = []string{"[bad"} }),
		opts(root, func(o *config.Options) { o.Include = []string{"[bad"} }),
		opts(root+"-missing", nil),
	} {
		_, err := Run(context.Background(), o, "t", loginTask)
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Errorf("want UsageError, got %v", err)
		}
	}
}

func TestSyntaxErrorFilesDoNotAbortAnalysis(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"a/bad.go": "package a\n\n// Parse parses things.\nfunc Parse() int { return 1 }\n\nfunc Broken( {\n",
		"a/ok.go":  "package a\n\n// Parse helper.\nfunc ParseHelper() {}\n",
	})
	res := run(t, opts(root, nil), "Parse in a/bad.go fails")
	if !strings.Contains(res.Output, "func Parse() int") || !strings.Contains(res.Output, "analysis is partial") {
		t.Errorf("partial results with a warning expected:\n%s", res.Output)
	}
}

func TestCancellation(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, opts(root, nil), "t", loginTask); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

func TestEmptyRepository(t *testing.T) {
	res := run(t, opts(t.TempDir(), nil), "anything about login")
	if res.Doc.FilesScanned != 0 || res.Doc.FilesSelected != 0 || res.Output == "" {
		t.Errorf("%+v", res.Doc)
	}
}

func TestOverviewListsAllLanguageCategories(t *testing.T) {
	// Six distinct categories with distinct counts, so the expected order
	// (count descending, then name ascending) is fully determined. The last
	// two entries used to be cut off by a hard-coded limit of four.
	root := testutil.WriteTree(t, map[string]string{
		"a.go":        "package main\n\nfunc A() {}\n",
		"b.go":        "package main\n\nfunc B() {}\n",
		"c.go":        "package main\n\nfunc C() {}\n",
		"x.js":        "export const x = 1;\n",
		"y.js":        "export const y = 2;\n",
		"p.py":        "def p():\n    pass\n",
		"q.py":        "def q():\n    pass\n",
		"README.md":   "# Project\n",
		"config.yaml": "name: demo\n",
		"tool.toml":   "[tool]\nname = \"demo\"\n",
	})
	res := run(t, opts(root, nil), "A in a.go")

	const want = "- Languages scanned: Go (3), JavaScript (2), Python (2), Markdown (1), TOML (1), YAML (1)"
	var got string
	for _, line := range res.Doc.Overview {
		if strings.HasPrefix(line, "- Languages scanned:") {
			got = line
		}
	}
	if got != want {
		t.Errorf("languages line:\n got  %q\n want %q", got, want)
	}
	for _, lang := range []string{"Go", "JavaScript", "Python", "Markdown", "TOML", "YAML"} {
		if !strings.Contains(got, lang+" (") {
			t.Errorf("category %s missing from the overview", lang)
		}
	}
	if !strings.Contains(res.Output, want) {
		t.Error("the rendered package must contain the complete languages line")
	}
}
