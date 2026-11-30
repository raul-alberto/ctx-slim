package ranking

import (
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/testfx"
	"github.com/raul-alberto/ctx-slim/internal/testutil"
)

var repo = []string{"internal/auth/login.go", "internal/auth/session.go", "cmd/a/main.go", "cmd/b/main.go", "web/src/components/Login.tsx", "scripts/seed.py"}

func TestParseTaskDiagnostics(t *testing.T) {
	cases := []struct {
		name, text string
		path       string
		line       int
	}{
		{"go compiler", "internal/auth/login.go:84:12: undefined: UserSession", "internal/auth/login.go", 84},
		{"dot slash", "./internal/auth/login.go:7: x", "internal/auth/login.go", 7},
		{"windows", `C:\Users\raul\proj\internal\auth\login.go:27: boom`, "internal/auth/login.go", 27},
		{"absolute unix", "/home/raul/proj/internal/auth/session.go:36 +0x1d", "internal/auth/session.go", 36},
		{"typescript", "src/components/Login.tsx:42", "web/src/components/Login.tsx", 42},
		{"python", `  File "scripts/seed.py", line 5, in seed`, "scripts/seed.py", 5},
		{"stack frame", "\tgithub.com/x/y/internal/auth/login.go:9 +0x4f", "internal/auth/login.go", 9},
	}
	for _, c := range cases {
		task := ParseTask(c.text, repo)
		if len(task.Diagnostics) != 1 || task.Diagnostics[0].Path != c.path || task.Diagnostics[0].Line != c.line {
			t.Errorf("%s: %+v", c.name, task.Diagnostics)
			continue
		}
		if len(task.Paths) != 1 || task.Paths[0] != c.path {
			t.Errorf("%s: paths %v", c.name, task.Paths)
		}
	}
}

func TestParseTaskPathVerification(t *testing.T) {
	task := ParseTask("see src/missing/file.go:5 and http://example.com:8080/x and version 1.2.3", repo)
	if len(task.Paths) != 0 || len(task.Diagnostics) != 0 {
		t.Errorf("non-existent paths must not be selected: %+v", task)
	}
	if len(task.Unresolved) == 0 || task.Unresolved[0] != "src/missing/file.go" {
		t.Errorf("unresolved: %v", task.Unresolved)
	}
	amb := ParseTask("problem in main.go", repo)
	if len(amb.Paths) != 2 || !amb.Ambiguous["cmd/a/main.go"] {
		t.Errorf("ambiguous bare file names must be flagged: %+v", amb)
	}
	many := ParseTask("see a.go", []string{"a/a.go", "b/a.go", "c/a.go", "d/a.go"})
	if len(many.Paths) != 0 {
		t.Error("names matching more than 3 files are too ambiguous to use")
	}
}

func TestParseTaskAbsolutePathsAreRewritten(t *testing.T) {
	task := ParseTask(`crash at /home/raul/secret-project/internal/auth/login.go:12 and C:\Users\raul\p\internal\auth\session.go:3`, repo)
	if strings.Contains(task.Text, "raul") || !strings.Contains(task.Text, "internal/auth/login.go:12") || !strings.Contains(task.Text, "internal/auth/session.go:3") {
		t.Errorf("absolute local paths must be rewritten relative to the repo: %q", task.Text)
	}
}

func TestParseTaskWordsAndIdentifiers(t *testing.T) {
	task := ParseTask("The `saveUser` function panics in UserSession.Refresh when user_id is empty; call login() again", repo)
	for _, want := range []string{"saveUser", "UserSession", "user_id", "login"} {
		if !contains(task.Identifiers, want) {
			t.Errorf("identifier %q missing from %v", want, task.Identifiers)
		}
	}
	if contains(task.Identifiers, "function") || contains(task.Identifiers, "The") {
		t.Errorf("plain words are not identifiers: %v", task.Identifiers)
	}
	for _, stop := range []string{"the", "when", "is", "in"} {
		if contains(task.Keywords, stop) {
			t.Errorf("stop word %q kept", stop)
		}
	}
	for _, want := range []string{"save", "user", "session", "refresh", "usersession"} {
		if !contains(task.Keywords, want) {
			t.Errorf("keyword %q missing from %v", want, task.Keywords)
		}
	}
}

func TestParseTaskMultilingual(t *testing.T) {
	pt := ParseTask("O pedido de autenticação falha quando as credenciais são válidas. Não consigo entrar.", repo)
	for _, want := range []string{"autenticacao", "credencial", "valida"} {
		if !contains(pt.Keywords, want) {
			t.Errorf("%q missing from %v", want, pt.Keywords)
		}
	}
	for _, stop := range []string{"quando", "falha", "não", "nao"} {
		if contains(pt.Keywords, stop) {
			t.Errorf("stop word %q kept in %v", stop, pt.Keywords)
		}
	}
	empty := ParseTask("   ", repo)
	if len(empty.Keywords) != 0 || len(empty.Identifiers) != 0 {
		t.Error("empty task")
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func rank(t *testing.T, fixture, text string) (*Task, []*Scored, []*Scored) {
	t.Helper()
	ix := testfx.Index(t, testutil.Fixture(t, fixture))
	task := ParseTask(text, testfx.Paths(ix))
	ranked := Rank(ix, task)
	sel, _ := Select(ranked, 8)
	return task, ranked, sel
}

func selectedPaths(sel []*Scored) []string {
	var out []string
	for _, s := range sel {
		out = append(out, s.Entry.File.Path)
	}
	return out
}

func TestRankExplicitFileAndDiagnostic(t *testing.T) {
	_, _, sel := rank(t, "diagnostic-project", "internal/auth/login.go:11:20: undefined: UserSession")
	if len(sel) == 0 || sel[0].Entry.File.Path != "internal/auth/login.go" {
		t.Fatalf("selected: %v", selectedPaths(sel))
	}
	top := sel[0]
	if !top.Explicit || len(top.DiagLines) != 1 || top.DiagLines[0] != 11 || top.Score < 140 {
		t.Errorf("%+v", top)
	}
	joined := strings.Join(top.ReasonTexts(), " | ")
	if !strings.Contains(joined, "Explicitly referenced") || !strings.Contains(joined, "line 11") {
		t.Errorf("reasons: %s", joined)
	}
	// the diagnostic line lies inside Login, which must be a focus symbol of level 4
	var found bool
	for _, f := range top.Focus {
		if top.Entry.Analysis.Symbols[f.Sym].Name == "Login" && f.Level == 4 {
			found = true
		}
	}
	if !found {
		t.Errorf("Login must be the diagnostic focus symbol: %+v", top.Focus)
	}
}

func TestRankExactSymbol(t *testing.T) {
	_, _, sel := rank(t, "basic-go-project", "Handler.Login always responds with a 500")
	if len(sel) == 0 || sel[0].Entry.File.Path != "internal/api/handlers.go" {
		t.Fatalf("selected: %v", selectedPaths(sel))
	}
	if f, ok := sel[0].HasFocus(indexOfSymbol(sel[0], "Login")); !ok || f.Level != 3 {
		t.Errorf("exact symbol focus expected: %+v", sel[0].Focus)
	}
}

func indexOfSymbol(s *Scored, name string) int {
	for i, sym := range s.Entry.Analysis.Symbols {
		if sym.Name == name {
			return i
		}
	}
	return -1
}

func TestRankErrorMessageAndDescription(t *testing.T) {
	_, _, sel := rank(t, "basic-go-project", `the response body says "session store unavailable"`)
	if len(sel) == 0 || sel[0].Entry.File.Path != "internal/auth/session.go" {
		t.Errorf("error message should lead to its declaring file: %v", selectedPaths(sel))
	}
	_, _, sel = rank(t, "basic-go-project", "the invoice total is wrong")
	if len(sel) == 0 || sel[0].Entry.File.Path != "internal/billing/invoice.go" {
		t.Errorf("generic description: %v", selectedPaths(sel))
	}
}

func TestRankRouteSignal(t *testing.T) {
	_, ranked, _ := rank(t, "basic-go-project", "orders endpoint returns an empty list")
	var routes, handlers bool
	for _, s := range ranked {
		for _, r := range s.ReasonTexts() {
			if strings.HasPrefix(r, "Registers route GET /orders") {
				routes = true
			}
			if strings.Contains(r, "ListOrders") && strings.Contains(r, "handler") {
				handlers = true
			}
		}
	}
	if !routes || !handlers {
		t.Errorf("route/handler signals missing (routes=%v handlers=%v)", routes, handlers)
	}
}

func TestRankIrrelevantAndVagueTasks(t *testing.T) {
	_, ranked, sel := rank(t, "basic-go-project", "The login endpoint returns HTTP 500 when a user submits valid credentials.")
	for _, p := range selectedPaths(sel) {
		if strings.Contains(p, "billing") || strings.Contains(p, "util") {
			t.Errorf("unrelated file selected: %s", p)
		}
	}
	if len(ranked) == 0 {
		t.Fatal("nothing ranked")
	}
	_, _, sel = rank(t, "basic-go-project", "it is broken, please fix it")
	if len(sel) != 0 {
		t.Errorf("a vague task must not select files: %v", selectedPaths(sel))
	}
	if Confidence(nil) != "none" {
		t.Error("confidence")
	}
	_, _, sel = rank(t, "basic-go-project", "")
	if len(sel) != 0 {
		t.Error("empty task selects nothing")
	}
}

func TestRankDocsDoNotBeatCode(t *testing.T) {
	_, _, sel := rank(t, "diagnostic-project", "authentication notes login")
	if len(sel) > 0 && strings.HasSuffix(sel[0].Entry.File.Path, ".md") {
		t.Errorf("documentation must not outrank code: %v", selectedPaths(sel))
	}
}

func TestRankIsDeterministic(t *testing.T) {
	a := strings.Join(selectedPaths(second(rank(t, "basic-go-project", "login credentials session"))), ",")
	b := strings.Join(selectedPaths(second(rank(t, "basic-go-project", "login credentials session"))), ",")
	if a != b || a == "" {
		t.Errorf("%q vs %q", a, b)
	}
}

func second(_ *Task, _ []*Scored, sel []*Scored) []*Scored { return sel }

func TestSelectLimitsAndNearMisses(t *testing.T) {
	_, ranked, _ := rank(t, "basic-go-project", "login credentials session user")
	sel, near := Select(ranked, 2)
	if len(sel) != 2 || len(near) == 0 {
		t.Errorf("sel=%d near=%d", len(sel), len(near))
	}
	for _, s := range sel {
		if s.Score < MinScore {
			t.Error("selected below threshold")
		}
	}
}

func TestTermRarity(t *testing.T) {
	ix := testfx.Index(t, testutil.Fixture(t, "basic-go-project"))
	if TermRarity(ix, "invoice") < 2 || TermRarity(ix, "zzzznotthere") != 3 {
		t.Error("rare terms must have high rarity")
	}
	_ = index.Normalize
}
