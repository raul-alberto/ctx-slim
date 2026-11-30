package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/testutil"
)

type fakeClip struct {
	got   string
	calls int
	err   error
}

func (f *fakeClip) Copy(_ context.Context, text string) error {
	f.calls++
	if f.err != nil {
		return f.err
	}
	f.got = text
	return nil
}

type env struct {
	clip           *fakeClip
	stdout, stderr *bytes.Buffer
	stdin          string
}

func (e *env) run(args ...string) int { return e.runCtx(context.Background(), args...) }

func (e *env) runCtx(ctx context.Context, args ...string) int {
	e.stdout, e.stderr = &bytes.Buffer{}, &bytes.Buffer{}
	return Run(ctx, args, Deps{Clipboard: e.clip, Stdin: strings.NewReader(e.stdin), Stdout: e.stdout, Stderr: e.stderr})
}

func newEnv() *env { return &env{clip: &fakeClip{}} }

const task = "The login endpoint returns HTTP 500 when a user submits valid credentials."

func TestPackCopiesToClipboard(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	if code := e.run("pack", "--root", root, "--task", task); code != ExitOK {
		t.Fatalf("exit %d: %s", code, e.stderr)
	}
	if e.clip.calls != 1 || !strings.Contains(e.clip.got, "# ctx-slim Context Package") || !strings.Contains(e.clip.got, "func (s *Service) Login(") {
		t.Errorf("clipboard got %q", e.clip.got)
	}
	out := e.stdout.String()
	for _, want := range []string{"ctx-slim v0.1.0", "Repository analyzed successfully.", "Files scanned:", "Files selected:", "Symbols extracted:", "Estimated tokens:", "Budget:", "8,000", "[OK] Context package copied to clipboard."} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "## Task") || strings.Contains(out, "func (s *Service)") {
		t.Error("the package must not be printed when the clipboard copy succeeds")
	}
	if !strings.Contains(out, "approximate") {
		t.Error("estimates must be labelled approximate")
	}
	if strings.Contains(out, root) || strings.Contains(e.stderr.String(), root) {
		t.Error("absolute paths must not be printed")
	}
}

func TestClipboardFailureIsReportedAndOutputPreserved(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	e.clip.err = errors.New("no supported clipboard utility available")
	code := e.run("pack", "--root", root, "--task", task)
	if code != ExitClipboard {
		t.Fatalf("exit %d", code)
	}
	errOut := e.stderr.String()
	if !strings.Contains(errOut, "[ERROR] Could not copy to the clipboard") || !strings.Contains(errOut, "--stdout") || !strings.Contains(errOut, "--out") {
		t.Errorf("alternative must be suggested:\n%s", errOut)
	}
	if strings.Contains(e.stdout.String(), "[OK] Context package copied") {
		t.Error("failure must never be reported as success")
	}
	i := strings.Index(errOut, "saved to ")
	if i < 0 {
		t.Fatalf("the package must not be silently discarded:\n%s", errOut)
	}
	path := strings.TrimSuffix(strings.Fields(errOut[i+len("saved to "):])[0], "")
	defer os.Remove(path)
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "# ctx-slim Context Package") {
		t.Errorf("fallback file: %v", err)
	}
}

func TestStdoutAndOutFile(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	if code := e.run("pack", "--root", root, "--task", task, "--stdout"); code != ExitOK {
		t.Fatal(e.stderr.String())
	}
	if !strings.HasPrefix(e.stdout.String(), "# ctx-slim Context Package") || e.clip.calls != 0 {
		t.Error("--stdout prints the package (only the package) and skips the clipboard")
	}
	if !strings.Contains(e.stderr.String(), "Files selected:") {
		t.Error("the summary goes to stderr when stdout carries the package")
	}
	file := filepath.Join(t.TempDir(), "ctx.md")
	if code := e.run("pack", "--root", root, "--task", task, "--out", file); code != ExitOK {
		t.Fatal(e.stderr.String())
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "## Selection Decisions") || e.clip.calls != 0 {
		t.Errorf("--out: %v", err)
	}
	if !strings.Contains(e.stdout.String(), "written to") {
		t.Error("confirmation expected")
	}
	if code := e.run("pack", "--root", root, "--task", task, "--out", filepath.Join(t.TempDir(), "no", "such", "dir.md")); code != ExitError {
		t.Errorf("unwritable --out must fail, got %d", code)
	}
}

func TestJSONFormat(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	if code := e.run("pack", "--root", root, "--task", task, "--stdout", "--format", "json"); code != ExitOK {
		t.Fatal(e.stderr.String())
	}
	var v map[string]any
	if err := json.Unmarshal(e.stdout.Bytes(), &v); err != nil {
		t.Fatalf("stdout must be valid JSON: %v", err)
	}
}

func TestPlanDoesNotCopyOrWrite(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	if code := e.run("plan", "--root", root, "--task", task); code != ExitOK {
		t.Fatal(e.stderr.String())
	}
	out := e.stdout.String()
	for _, want := range []string{"plan (nothing was copied or written)", "Selected files (", "internal/auth/login.go", "score", "Estimated package size: approximately", "heuristic-v1", "Keywords:", "Related symbols"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output lacks %q:\n%s", want, out)
		}
	}
	if e.clip.calls != 0 {
		t.Error("plan must not touch the clipboard")
	}
	if code := e.run("plan", "--root", root, "--task", "internal/auth/login.go:30: boom"); code != ExitOK || !strings.Contains(e.stdout.String(), "Diagnostics found:  internal/auth/login.go:30") {
		t.Error("plan shows extracted diagnostics")
	}
}

func TestTaskFileAndStdin(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	f := filepath.Join(t.TempDir(), "err.log")
	os.WriteFile(f, []byte("internal/auth/login.go:33: unexpected failure"), 0o644)
	if code := e.run("pack", "--root", root, "--task-file", f, "--stdout"); code != ExitOK || !strings.Contains(e.stdout.String(), "> 33 |") {
		t.Errorf("task file: %d %s", code, e.stderr)
	}
	e.stdin = "internal/auth/login.go:34: from stdin"
	if code := e.run("pack", "--root", root, "--task-file", "-", "--stdout"); code != ExitOK || !strings.Contains(e.stdout.String(), "> 34 |") {
		t.Errorf("stdin: %d %s", code, e.stderr)
	}
	if code := e.run("pack", "--root", root, "--task-file", filepath.Join(t.TempDir(), "missing.txt")); code != ExitUsage {
		t.Errorf("missing task file: %d", code)
	}
	big := filepath.Join(t.TempDir(), "big.log")
	os.WriteFile(big, bytes.Repeat([]byte("x"), maxTaskFile+10), 0o644)
	if code := e.run("pack", "--root", root, "--task-file", big); code != ExitUsage || !strings.Contains(e.stderr.String(), "larger than") {
		t.Errorf("oversized task file: %d", code)
	}
}

func TestUsageErrors(t *testing.T) {
	root := testutil.Fixture(t, "basic-go-project")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no task", []string{"pack", "--root", root}, "no task provided"},
		{"blank task", []string{"pack", "--root", root, "--task", "   "}, "no task provided"},
		{"both task sources", []string{"pack", "--task", "x", "--task-file", "y"}, "either --task or --task-file"},
		{"bad mode", []string{"pack", "--task", "x", "--mode", "huge"}, "invalid --mode"},
		{"bad format", []string{"pack", "--task", "x", "--format", "xml"}, "invalid --format"},
		{"tiny budget", []string{"pack", "--task", "x", "--budget", "10"}, "--budget must be at least"},
		{"bad depth", []string{"pack", "--task", "x", "--depth", "9"}, "--depth"},
		{"bad top-files", []string{"pack", "--task", "x", "--top-files", "0"}, "--top-files"},
		{"bad context lines", []string{"pack", "--task", "x", "--context-lines", "-1"}, "--context-lines"},
		{"no-clipboard alone", []string{"pack", "--root", root, "--task", "x", "--no-clipboard"}, "--no-clipboard needs --stdout or --out"},
		{"positional arg", []string{"pack", "--task", "x", "stray"}, "unexpected argument"},
		{"missing root", []string{"pack", "--root", filepath.Join(root, "nope"), "--task", "x"}, "cannot access root"},
		{"bad exclude", []string{"pack", "--root", root, "--task", "x", "--exclude", "[bad"}, "invalid --exclude"},
	}
	for _, c := range cases {
		e := newEnv()
		if code := e.run(c.args...); code != ExitUsage {
			t.Errorf("%s: exit %d (stderr: %s)", c.name, code, e.stderr)
			continue
		}
		if !strings.Contains(e.stderr.String(), c.want) {
			t.Errorf("%s: stderr lacks %q:\n%s", c.name, c.want, e.stderr)
		}
		if e.clip.calls != 0 || e.stdout.Len() != 0 {
			t.Errorf("%s: nothing may be produced on usage errors", c.name)
		}
	}
	e := newEnv()
	e.run("pack", "--root", root)
	if !strings.Contains(e.stderr.String(), `ctx-slim pack --task "Describe the problem"`) {
		t.Errorf("usage hint expected:\n%s", e.stderr)
	}
}

func TestBudgetErrors(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	huge := strings.Repeat("goroutine 1 [running]: login handler panic\n", 300)
	if code := e.run("pack", "--root", root, "--task", huge, "--budget", "500"); code != ExitError || !strings.Contains(e.stderr.String(), "task description alone") {
		t.Errorf("%d %s", code, e.stderr)
	}
}

func TestVersionHelpAndUnknown(t *testing.T) {
	e := newEnv()
	if code := e.run("version"); code != ExitOK || e.stdout.String() != "ctx-slim v"+Version+"\n" {
		t.Errorf("%d %q", code, e.stdout)
	}
	for _, args := range [][]string{{"help"}, {"--help"}, {"help", "pack"}, {"pack", "--help"}, {"plan", "-h"}, {"init", "-h"}} {
		if code := e.run(args...); code != ExitOK {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	e.run("help")
	for _, want := range []string{"pack", "plan", "init", "version", "offline"} {
		if !strings.Contains(e.stdout.String(), want) {
			t.Errorf("help lacks %q", want)
		}
	}
	e.run("pack", "--help")
	for _, flagName := range []string{"-root", "-task", "-task-file", "-budget", "-mode", "-context-lines", "-depth", "-top-files", "-include", "-exclude", "-format", "-out", "-stdout", "-no-clipboard", "-verbose"} {
		if !strings.Contains(e.stderr.String(), flagName) {
			t.Errorf("pack --help lacks %s", flagName)
		}
	}
	if code := e.run("frobnicate"); code != ExitUsage || !strings.Contains(e.stderr.String(), "unknown command") {
		t.Error("unknown command")
	}
	if code := e.run(); code != ExitUsage {
		t.Error("no args")
	}
	if code := e.run("pack", "--no-such-flag"); code != ExitUsage {
		t.Error("unknown flags must be rejected, not ignored")
	}
}

func TestInit(t *testing.T) {
	e := newEnv()
	root := t.TempDir()
	if code := e.run("init", "--root", root); code != ExitOK {
		t.Fatal(e.stderr.String())
	}
	target := filepath.Join(root, ".ctx-slimignore")
	b, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(b), "node_modules") {
		t.Fatal("template not written")
	}
	os.WriteFile(target, []byte("my own rules\n"), 0o644)
	if code := e.run("init", "--root", root); code != ExitError || !strings.Contains(e.stderr.String(), "already exists") {
		t.Errorf("existing file must not be overwritten: %d", code)
	}
	if b, _ := os.ReadFile(target); string(b) != "my own rules\n" {
		t.Error("file was modified")
	}
	if code := e.run("init", "--root", root, "--force"); code != ExitOK {
		t.Fatal("--force")
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), "Syntax") {
		t.Error("--force must overwrite")
	}
	if code := e.run("init", "--root", filepath.Join(root, "missing")); code != ExitUsage {
		t.Error("missing root")
	}
}

func TestInterruptReturns130(t *testing.T) {
	e, root := newEnv(), testutil.Fixture(t, "basic-go-project")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := e.runCtx(ctx, "pack", "--root", root, "--task", task); code != ExitInterrupt || e.clip.calls != 0 {
		t.Errorf("exit %d", code)
	}
}

func TestSecretsNeverReachTerminalOrClipboard(t *testing.T) {
	aws := "AKIA" + "IOSFODNN7EXAMPLE"
	root := testutil.WriteTree(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		".env":     "KEY=" + aws + "\n",
		"app/a.go": "package app\n\n// Connect opens the db.\nfunc Connect() string {\n\treturn \"" + aws + "\"\n}\n",
	})
	e := newEnv()
	for _, args := range [][]string{
		{"pack", "--root", root, "--task", "Connect in app/a.go fails", "--verbose"},
		{"plan", "--root", root, "--task", "Connect in app/a.go fails"},
	} {
		e.run(args...)
		for _, s := range []string{e.stdout.String(), e.stderr.String(), e.clip.got} {
			if strings.Contains(s, aws) {
				t.Errorf("%v: secret leaked", args)
			}
		}
	}
	if !strings.Contains(e.clip.got, "[REDACTED: POTENTIAL SECRET]") {
		t.Error("redacted package expected on the clipboard")
	}
}
