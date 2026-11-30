package ignore

import "testing"

func TestMatcher(t *testing.T) {
	m, errs := Parse(`
# comment
*.log
build/
/root-only.txt
docs/**/draft.md
internal/legacy/**
**/generated
!keep.log
\#hash
data/[0-9]?.csv
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	cases := []struct {
		path string
		dir  bool
		want bool
	}{
		{"app.log", false, true},
		{"a/b/app.log", false, true},
		{"keep.log", false, false}, // negation
		{"sub/keep.log", false, false},
		{"build", true, true},
		{"build", false, false}, // dir-only pattern does not match a file
		{"x/build", true, true},
		{"root-only.txt", false, true},
		{"sub/root-only.txt", false, false}, // anchored
		{"docs/draft.md", false, true},
		{"docs/a/b/draft.md", false, true},
		{"internal/legacy/x/y.go", false, true},
		{"internal/legacy", true, false},
		{"pkg/generated", true, true},
		{"generated", false, true},
		{"#hash", false, true},
		{"data/1a.csv", false, true},
		{"data/ab.csv", false, false},
		{"main.go", false, false},
	}
	for _, c := range cases {
		if got := m.Match(c.path, c.dir); got != c.want {
			t.Errorf("Match(%q, dir=%v) = %v, want %v", c.path, c.dir, got, c.want)
		}
	}
}

func TestMatchPathChecksParents(t *testing.T) {
	m, _ := Parse("build/\n!build/keep.txt\n")
	if !m.MatchPath("build/keep.txt", false) {
		t.Error("a file cannot be re-included when its parent directory is excluded")
	}
	if !m.MatchPath("a/build/x/y.go", false) {
		t.Error("files below an excluded directory must be ignored")
	}
	if m.MatchPath("src/main.go", false) {
		t.Error("unrelated path matched")
	}
}

func TestInvalidPatternsAreReportedNotFatal(t *testing.T) {
	m, errs := Parse("good.txt\n[abc\ntrailing\\\n[]\nalso-good\n")
	if len(errs) != 3 {
		t.Fatalf("want 3 errors, got %d: %v", len(errs), errs)
	}
	if !m.Match("good.txt", false) || !m.Match("also-good", false) {
		t.Error("valid patterns must still work")
	}
}

func TestEmptyMatcher(t *testing.T) {
	var m *Matcher
	if m.MatchPath("x", false) || !m.Empty() {
		t.Error("nil matcher must ignore nothing")
	}
	e, _ := Parse("# only comments\n\n")
	if !e.Empty() {
		t.Error("comment-only file must be empty")
	}
}
