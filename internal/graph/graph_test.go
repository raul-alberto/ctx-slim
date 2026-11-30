package graph

import (
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/ranking"
	"github.com/raul-alberto/ctx-slim/internal/testfx"
	"github.com/raul-alberto/ctx-slim/internal/testutil"
)

func setup(t *testing.T) (*index.Index, *Graph) {
	t.Helper()
	ix := testfx.Index(t, testutil.Fixture(t, "basic-go-project"))
	mod := ReadModulePath(ix)
	if mod != "example.com/shop" {
		t.Fatalf("module path: %q", mod)
	}
	return ix, Build(ix, mod)
}

func selection(t *testing.T, ix *index.Index, task string, n int) []*ranking.Scored {
	t.Helper()
	ranked := ranking.Rank(ix, ranking.ParseTask(task, testfx.Paths(ix)))
	sel, _ := ranking.Select(ranked, n)
	return sel
}

func TestPackageGraph(t *testing.T) {
	_, g := setup(t)
	api := g.Pkgs["internal/api"]
	if api == nil || api.Name != "api" || !api.Imports["internal/auth"] || api.Imports["internal/store"] {
		t.Fatalf("api: %+v", api)
	}
	auth := g.Pkgs["internal/auth"]
	if !auth.Imports["internal/store"] || !auth.ImportedBy["internal/api"] || !auth.ImportedBy["cmd/shop"] {
		t.Errorf("auth: %+v", auth)
	}
	if !auth.External["context"] || auth.External["example.com/shop/internal/store"] {
		t.Errorf("external imports must exclude local packages: %v", auth.External)
	}
	if g.Pkgs["internal/billing"].ImportedBy["internal/api"] {
		t.Error("unrelated packages must not be linked")
	}
}

func TestResolveImport(t *testing.T) {
	_, g := setup(t)
	if d, ok := g.ResolveImport("example.com/shop/internal/auth"); !ok || d != "internal/auth" {
		t.Error("local import")
	}
	for _, p := range []string{"net/http", "example.com/shopper/internal/auth", "example.com/shop/internal/missing", "github.com/x/y"} {
		if _, ok := g.ResolveImport(p); ok {
			t.Errorf("%s must not resolve", p)
		}
	}
	empty := Build(&index.Index{}, "")
	if _, ok := empty.ResolveImport("anything"); ok {
		t.Error("no module path means nothing is local")
	}
}

func TestExpandFindsUsedDeclarationsAndTests(t *testing.T) {
	ix, g := setup(t)
	sel := selection(t, ix, "Service.Login fails for valid users", 1)
	if len(sel) == 0 || sel[0].Entry.File.Path != "internal/auth/login.go" {
		t.Fatalf("selection: %v", sel)
	}
	rel := g.Expand(sel, 1, 20)
	got := map[string]bool{}
	var tests []string
	for _, r := range rel {
		name := r.Entry.File.Path + ":" + r.Entry.Analysis.Symbols[r.Sym].Name
		got[name] = true
		if r.Test {
			tests = append(tests, name)
		}
		if r.Depth != 1 || r.Via == "" {
			t.Errorf("%s: depth/via %+v", name, r)
		}
	}
	for _, want := range []string{"internal/auth/session.go:Session", "internal/auth/session.go:ErrSessionStore"} {
		if !got[want] {
			t.Errorf("%s missing from %v", want, got)
		}
	}
	if len(tests) == 0 || !strings.Contains(tests[0], "login_test.go:TestLoginRejectsUnknownUser") {
		t.Errorf("related tests: %v", tests)
	}
	for name := range got {
		if strings.Contains(name, "billing") || strings.Contains(name, "util") {
			t.Errorf("unrelated symbol pulled in: %s", name)
		}
		if strings.HasPrefix(name, "internal/auth/login.go") {
			t.Errorf("symbols of already selected files must not be repeated: %s", name)
		}
	}
}

func TestExpandBoundsAndDepth(t *testing.T) {
	ix, g := setup(t)
	sel := selection(t, ix, "Service.Login fails for valid users", 1)
	d0 := g.Expand(sel, 0, 20)
	for _, r := range d0 {
		if !r.Test {
			t.Errorf("depth 0 must only return tests, got %+v", r)
		}
	}
	if c := g.Expand(sel, 3, 1); countNonTest(c) > 1 {
		t.Errorf("maxRelated must bound the result: %d", countNonTest(c))
	}
	deep := g.Expand(sel, 3, 50)
	shallow := g.Expand(sel, 1, 50)
	if countNonTest(deep) < countNonTest(shallow) {
		t.Error("deeper expansion cannot return less")
	}
	if a, b := g.Expand(sel, 2, 20), g.Expand(sel, 2, 20); len(a) != len(b) {
		t.Error("non-deterministic")
	}
}

func countNonTest(rs []Related) int {
	n := 0
	for _, r := range rs {
		if !r.Test {
			n++
		}
	}
	return n
}

func TestQualifiedReferencesAcrossPackages(t *testing.T) {
	ix, g := setup(t)
	sel := selection(t, ix, "NewHandler wiring is wrong", 1)
	if len(sel) == 0 {
		t.Fatal("no selection")
	}
	var found bool
	for _, r := range g.Expand(sel, 1, 20) {
		if r.Entry.File.Path == "internal/auth/login.go" && r.Entry.Analysis.Symbols[r.Sym].Name == "Service" {
			found = true
		}
	}
	if !found {
		t.Error("auth.Service referenced from the api package must be found through the import")
	}
}

func TestDescribe(t *testing.T) {
	_, g := setup(t)
	lines := g.Describe([]string{"internal/auth", "internal/missing"})
	if len(lines) != 1 || !strings.Contains(lines[0], "imports internal/store") || !strings.Contains(lines[0], "imported by cmd/shop, internal/api") {
		t.Errorf("%v", lines)
	}
}
