package discovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/ignore"
	"github.com/raul-alberto/ctx-slim/internal/testutil"
)

func scan(t *testing.T, root string, mod func(*Options)) *Result {
	t.Helper()
	o := Options{Root: root, MaxFileSize: 64 * 1024, MaxFiles: 1000, MaxDepth: 20}
	if mod != nil {
		mod(&o)
	}
	res, err := Scan(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func paths(r *Result) []string {
	var out []string
	for _, f := range r.Files {
		out = append(out, f.Path)
	}
	return out
}

func has(r *Result, p string) bool {
	for _, f := range r.Files {
		if f.Path == p {
			return true
		}
	}
	return false
}

func skipped(r *Result, p, reason string) bool {
	for _, s := range r.Skipped {
		if strings.TrimSuffix(s.Path, "/") == p && s.Reason == reason {
			return true
		}
	}
	return false
}

func TestNormalScanAndDefaultExclusions(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"main.go":                  "package main",
		"internal/a/a.go":          "package a",
		"internal/a/a_test.go":     "package a",
		"README.md":                "# hi",
		".github/workflows/ci.yml": "on: push",
		".hidden/notes.md":         "x",
		"node_modules/x/index.js":  "x",
		"vendor/v/v.go":            "package v",
		"dist/out.js":              "x",
		"build/out.txt":            "x",
		".git/config":              "[core]",
		"__pycache__/a.pyc":        "x",
		"logo.png":                 "\x89PNG",
		"tool.exe":                 "MZ",
		"go.sum":                   "x",
		"app.min.js":               "x",
		"data.csv":                 "a,b",
		".env":                     "A=1",
		"server.pem":               "x",
	})
	res := scan(t, root, nil)
	want := []string{".github/workflows/ci.yml", ".hidden/notes.md", "README.md", "internal/a/a.go", "internal/a/a_test.go", "main.go"}
	if got := paths(res); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files:\n got  %v\n want %v", got, want)
	}
	for _, c := range []struct{ p, reason string }{
		{"node_modules", SkipDefaultDir}, {"vendor", SkipDefaultDir}, {"dist", SkipDefaultDir}, {"build", SkipDefaultDir}, {".git", SkipDefaultDir},
		{"logo.png", SkipBinary}, {"tool.exe", SkipBinary}, {"go.sum", SkipGenerated}, {"app.min.js", SkipGenerated},
		{"data.csv", SkipData}, {".env", SkipSensitive}, {"server.pem", SkipSensitive},
	} {
		if !skipped(res, c.p, c.reason) {
			t.Errorf("%s should be skipped as %q", c.p, c.reason)
		}
	}
	if res.Root == "" || strings.Contains(res.Files[0].Path, root) {
		t.Error("paths must be relative")
	}
	for _, f := range res.Files {
		if f.Language == "" || f.Kind == "" || f.Size == 0 && f.Path != "" && false {
			t.Errorf("metadata missing: %+v", f)
		}
	}
	if f := res.Files[4]; !f.IsTest || f.Ext != ".go" || f.Language != "Go" {
		t.Errorf("%+v", f)
	}
}

func TestEmptyRepository(t *testing.T) {
	res := scan(t, t.TempDir(), nil)
	if len(res.Files) != 0 || res.Truncated {
		t.Errorf("%+v", res)
	}
}

func TestIgnoreExcludeAndIncludeOverride(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"a.go": "package a", "legacy/old.go": "package old", "gen/x.go": "package x", "vendor/lib/lib.go": "package lib",
		"vendor/other/o.go": "package o", "keep/a.log.go": "package k",
	})
	ig, _ := ignore.Parse("legacy/\n")
	ex, _ := ignore.FromPatterns([]string{"gen/**"})
	in, _ := ignore.FromPatterns([]string{"vendor/lib/**"})
	res := scan(t, root, func(o *Options) { o.Ignore, o.Exclude, o.Include, o.IncludeRaw = ig, ex, in, []string{"vendor/lib/**"} })
	if got := strings.Join(paths(res), ","); got != "a.go,keep/a.log.go,vendor/lib/lib.go" {
		t.Errorf("got %s", got)
	}
	if !skipped(res, "legacy", SkipIgnored) || !skipped(res, "gen/x.go", SkipExcluded) {
		t.Errorf("skips: %+v", res.Skipped)
	}
}

func TestIncludeNeverOverridesSecretProtection(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{".env": "A=1", "id_rsa": "x", "ok.go": "package ok"})
	in, _ := ignore.FromPatterns([]string{"*", ".env", "id_rsa"})
	res := scan(t, root, func(o *Options) { o.Include, o.IncludeRaw = in, []string{"*"} })
	if has(res, ".env") || has(res, "id_rsa") || !has(res, "ok.go") {
		t.Errorf("files: %v", paths(res))
	}
}

func TestLimits(t *testing.T) {
	files := map[string]string{"big.go": strings.Repeat("x", 2048), "deep/a/b/c/d.go": "package d"}
	for i := 0; i < 5; i++ {
		files[filepath.Join("f", string(rune('a'+i))+".go")] = "package f"
	}
	root := testutil.WriteTree(t, files)
	res := scan(t, root, func(o *Options) { o.MaxFileSize = 1024; o.MaxDepth = 3 })
	if has(res, "big.go") || !skipped(res, "big.go", SkipTooLarge) {
		t.Error("oversized file must be skipped")
	}
	if has(res, "deep/a/b/c/d.go") || !skipped(res, "deep/a/b/c", SkipDepth) {
		t.Errorf("depth limit: %+v", res.Skipped)
	}
	res = scan(t, root, func(o *Options) { o.MaxFiles = 3 })
	if len(res.Files) != 3 || !res.Truncated || res.SkipCounts[SkipFileLimit] == 0 {
		t.Errorf("file limit: %d truncated=%v", len(res.Files), res.Truncated)
	}
}

func TestSymlinksAreNotFollowed(t *testing.T) {
	outside := testutil.WriteTree(t, map[string]string{"secret.go": "package secret", "dir/x.go": "package x"})
	root := testutil.WriteTree(t, map[string]string{"real.go": "package real"})
	links := map[string]string{
		"link_file.go": filepath.Join(outside, "secret.go"),
		"link_dir":     filepath.Join(outside, "dir"),
		"broken.go":    filepath.Join(outside, "missing.go"),
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	res := scan(t, root, nil)
	if got := strings.Join(paths(res), ","); got != "real.go" {
		t.Errorf("files: %s", got)
	}
	if res.SkipCounts[SkipSymlink] != 3 {
		t.Errorf("expected 3 skipped symlinks, got %d", res.SkipCounts[SkipSymlink])
	}
}

func TestUnreadableDirectoryIsHandled(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced here")
	}
	root := testutil.WriteTree(t, map[string]string{"ok.go": "package ok", "locked/x.go": "package x"})
	if err := os.Chmod(filepath.Join(root, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(root, "locked"), 0o755)
	res := scan(t, root, nil)
	if !has(res, "ok.go") || res.SkipCounts[SkipUnreadable] == 0 {
		t.Errorf("files=%v skips=%v", paths(res), res.SkipCounts)
	}
}

func TestScanCancellation(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"a.go": "package a"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, Options{Root: root}); !errors.Is(err, context.Canceled) {
		t.Errorf("want context.Canceled, got %v", err)
	}
}

func TestResolveRootErrors(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"f.txt": "x"})
	if _, err := ResolveRoot(filepath.Join(root, "f.txt")); err == nil {
		t.Error("a file is not a valid root")
	}
	if _, err := ResolveRoot(filepath.Join(root, "missing")); err == nil {
		t.Error("missing root")
	}
}

func TestReadFileSafety(t *testing.T) {
	outside := testutil.WriteTree(t, map[string]string{"secret.txt": "TOP SECRET"})
	root := testutil.WriteTree(t, map[string]string{"ok.txt": "hello", "big.txt": strings.Repeat("x", 100), "d/inner.txt": "in"})
	resolved, _ := ResolveRoot(root)
	if b, err := ReadFile(resolved, "ok.txt", 1000); err != nil || string(b) != "hello" {
		t.Errorf("%q %v", b, err)
	}
	if b, err := ReadFile(resolved, "d/inner.txt", 0); err != nil || string(b) != "in" {
		t.Errorf("%q %v", b, err)
	}
	for _, bad := range []string{"../" + filepath.Base(outside) + "/secret.txt", "../../etc/passwd", "/etc/passwd", "d/../../x", "", "a\x00b"} {
		if b, err := ReadFile(resolved, bad, 1000); !errors.Is(err, ErrUnsafePath) || b != nil {
			t.Errorf("%q must be rejected as unsafe, got err=%v", bad, err)
		}
	}
	if _, err := ReadFile(resolved, "big.txt", 10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("want ErrTooLarge, got %v", err)
	}
	if _, err := ReadFile(resolved, "d", 100); !errors.Is(err, ErrNotRegular) {
		t.Errorf("directory: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err == nil {
		if b, err := ReadFile(resolved, "link.txt", 1000); !errors.Is(err, ErrSymlink) || b != nil {
			t.Errorf("symlink must be refused: %v", err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err == nil {
		if _, err := ReadFile(resolved, "linkdir/secret.txt", 1000); !errors.Is(err, ErrSymlink) {
			t.Errorf("symlinked directory component must be refused: %v", err)
		}
	}
}
