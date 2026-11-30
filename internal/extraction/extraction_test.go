package extraction

import (
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/config"
	"github.com/raul-alberto/ctx-slim/internal/graph"
	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/ranking"
	"github.com/raul-alberto/ctx-slim/internal/testfx"
	"github.com/raul-alberto/ctx-slim/internal/testutil"
	"github.com/raul-alberto/ctx-slim/internal/tokenizer"
)

func build(t *testing.T, fixture, task string, mode config.Mode, ctxLines int) ([]Section, *index.Index) {
	t.Helper()
	ix := testfx.Index(t, testutil.Fixture(t, fixture))
	tk := ranking.ParseTask(task, testfx.Paths(ix))
	sel, _ := ranking.Select(ranking.Rank(ix, tk), 6)
	g := graph.Build(ix, graph.ReadModulePath(ix))
	secs, warns := Build(Input{Index: ix, Selected: sel, Related: g.Expand(sel, 1, 20), Task: tk},
		Options{Mode: mode, ContextLines: ctxLines, Est: tokenizer.Heuristic{}})
	if len(warns) != 0 {
		t.Logf("warnings: %v", warns)
	}
	return secs, ix
}

func variants(secs []Section, file, title string) []Variant {
	for _, s := range secs {
		if s.File == file && strings.HasPrefix(s.Title, title) {
			return s.Variants
		}
	}
	return nil
}

func TestBalancedOffersBodyThenSignature(t *testing.T) {
	secs, _ := build(t, "basic-go-project", "Service.Login returns the wrong error", config.ModeBalanced, 10)
	vs := variants(secs, "internal/auth/login.go", "Service.Login")
	if len(vs) != 2 {
		t.Fatalf("variants: %+v", vs)
	}
	body, sig := vs[0], vs[1]
	if body.Category != CatSource || body.Level != "full" || sig.Category != CatSymbols || sig.Level != "signature" {
		t.Errorf("%+v / %+v", body, sig)
	}
	if body.Tokens <= sig.Tokens {
		t.Error("the body must cost more than the signature")
	}
	lines := strings.Split(body.Text, "\n")
	if !strings.Contains(lines[0], "// Login verifies credentials") || !strings.HasSuffix(strings.TrimSpace(lines[len(lines)-1]), "| }") {
		t.Errorf("a function body must be complete (doc comment to closing brace):\n%s", body.Text)
	}
	if strings.Contains(sig.Text, "return sess, nil") || !strings.Contains(sig.Text, "func (s *Service) Login(") || !strings.Contains(sig.Text, "// L") {
		t.Errorf("signature must not contain the body and must carry the line range: %s", sig.Text)
	}
}

func TestSkeletonNeverContainsBodies(t *testing.T) {
	secs, _ := build(t, "basic-go-project", "Service.Login returns the wrong error", config.ModeSkeleton, 10)
	if len(secs) == 0 {
		t.Fatal("no sections")
	}
	for _, s := range secs {
		for _, v := range s.Variants {
			if v.Level == "full" || v.Level == "excerpt" {
				t.Errorf("skeleton produced %s variant for %s", v.Level, s.ID)
			}
			if strings.Contains(v.Text, "ErrSessionStore\n") && strings.Contains(v.Text, "return nil, ") {
				t.Errorf("body leaked: %s", v.Text)
			}
		}
	}
}

func TestFullModeIncludesCompleteFile(t *testing.T) {
	secs, _ := build(t, "basic-go-project", "internal/store/user.go FindByEmail", config.ModeFull, 10)
	vs := variants(secs, "internal/store/user.go", "internal/store/user.go")
	if len(vs) != 2 || vs[0].Level != "full" || !strings.Contains(vs[0].Text, "func NewUserStore()") || !strings.Contains(vs[0].Text, "FindByEmail") {
		t.Fatalf("%+v", vs)
	}
	if vs[1].Level != "signature" || vs[1].Tokens >= vs[0].Tokens {
		t.Errorf("fallback must be a cheaper skeleton: %+v", vs[1])
	}
}

func TestErrorWindowsAndMarkers(t *testing.T) {
	secs, _ := build(t, "diagnostic-project", "internal/auth/login.go:11:20: undefined: UserSession", config.ModeBalanced, 4)
	vs := variants(secs, "internal/auth/login.go", "Login")
	if len(vs) < 3 {
		t.Fatalf("variants: %+v", vs)
	}
	first := vs[0]
	if first.Level != "full" || !strings.Contains(first.Title, "error at line 11") || !strings.Contains(first.Text, "> 11 |") {
		t.Errorf("the enclosing function must be shown completely with the error line marked:\n%s", first.Text)
	}
	if strings.Count(first.Text, "\n> ") != 0 && strings.Count(first.Text, ">") < 1 {
		t.Error("marker")
	}
	win := vs[1]
	if win.Level != "excerpt" || !strings.Contains(win.Title, "excerpt around line 11") || !strings.Contains(win.Title, "of 20") {
		t.Errorf("excerpts must be labelled with their range: %q", win.Title)
	}
	if vs[len(vs)-1].Level != "signature" {
		t.Error("the leanest variant must be the signature")
	}
	for _, v := range vs {
		if v.Level == "excerpt" && !strings.Contains(v.Text, "> 11 |") {
			t.Errorf("error line marker missing in %s", v.Title)
		}
	}
	// preserved original line numbers
	if !strings.Contains(first.Text, " 9 |") && !strings.Contains(first.Text, "  9 |") {
		t.Errorf("line numbers must be preserved:\n%s", first.Text)
	}
}

func TestContextLinesControlWindowSize(t *testing.T) {
	small, _ := build(t, "diagnostic-project", "web/src/components/Login.tsx:9: TypeError", config.ModeBalanced, 2)
	large, _ := build(t, "diagnostic-project", "web/src/components/Login.tsx:9: TypeError", config.ModeBalanced, 8)
	vs, vl := variants(small, "web/src/components/Login.tsx", "lines"), variants(large, "web/src/components/Login.tsx", "lines")
	if len(vs) == 0 || len(vl) == 0 {
		t.Fatalf("windows missing: %d %d", len(vs), len(vl))
	}
	if strings.Count(vl[0].Text, "\n") <= strings.Count(vs[0].Text, "\n") {
		t.Error("more context lines must produce a larger window")
	}
	if !strings.Contains(vs[0].Text, ">  9 |") || !strings.Contains(vs[0].Title, "excerpt") {
		t.Errorf("non-Go files get labelled excerpts with the line marked: %+v", vs[0])
	}
}

func TestTextFilesGetMatchingLinesNotStructure(t *testing.T) {
	secs, _ := build(t, "diagnostic-project", "the Login form shows Invalid credentials on submit", config.ModeSkeleton, 10)
	var found bool
	for _, s := range secs {
		if s.File == "web/src/components/Login.tsx" {
			found = true
			v := s.Variants[len(s.Variants)-1]
			if v.Level != "matches" || !strings.Contains(v.Title, "text-based") || !strings.Contains(v.Text, "L") {
				t.Errorf("%+v", v)
			}
		}
	}
	if !found {
		t.Error("the tsx file should have been selected")
	}
}

func TestRoutesSection(t *testing.T) {
	secs, _ := build(t, "basic-go-project", "POST /login returns 500 from Register in routes.go", config.ModeBalanced, 10)
	var routes *Section
	for i := range secs {
		if secs[i].ID == "routes" {
			routes = &secs[i]
		}
	}
	if routes == nil {
		t.Fatal("routes section missing")
	}
	txt := routes.Variants[0].Text
	if !strings.Contains(txt, "`POST /login` → `h.Login`") || !strings.Contains(txt, "heuristic") || !strings.Contains(txt, "net/http, direct") {
		t.Errorf("%s", txt)
	}
}

func TestSecretsNeverReachSections(t *testing.T) {
	aws := "AKIA" + "IOSFODNN7EXAMPLE"
	root := testutil.WriteTree(t, map[string]string{
		"go.mod":    "module x\n\ngo 1.22\n",
		"cfg/c.go":  "package cfg\n\n// Load reads the config.\nfunc Load() string {\n\tkey := \"" + aws + "\"\n\treturn key\n}\n",
		"notes.txt": "config key " + aws + " rotate soon\n",
	})
	ix := testfx.Index(t, root)
	tk := ranking.ParseTask("Load in cfg/c.go and notes.txt config key", testfx.Paths(ix))
	sel, _ := ranking.Select(ranking.Rank(ix, tk), 5)
	secs, _ := Build(Input{Index: ix, Selected: sel, Task: tk}, Options{Mode: config.ModeFull, ContextLines: 5, Est: tokenizer.Heuristic{}})
	if len(secs) == 0 {
		t.Fatal("no sections")
	}
	for _, s := range secs {
		for _, v := range s.Variants {
			if strings.Contains(v.Text, aws) {
				t.Errorf("secret leaked into %s/%s", s.ID, v.Level)
			}
		}
	}
}
