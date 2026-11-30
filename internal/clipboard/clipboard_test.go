package clipboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeEnv(goos string, bins []string, env map[string]string, procVersion string) Env {
	return Env{
		GOOS: goos,
		LookPath: func(n string) (string, error) {
			for _, b := range bins {
				if b == n {
					return "/fake/" + n, nil
				}
			}
			return "", errors.New("not found")
		},
		Getenv: func(k string) string { return env[k] },
		ReadFile: func(string) ([]byte, error) {
			if procVersion == "" {
				return nil, os.ErrNotExist
			}
			return []byte(procVersion), nil
		},
	}
}

func names(cs []Command) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

func TestCandidates(t *testing.T) {
	cases := []struct {
		name string
		env  Env
		want string
		err  string
	}{
		{"windows", fakeEnv("windows", []string{"clip.exe"}, nil, ""), "clip.exe", ""},
		{"windows missing", fakeEnv("windows", nil, nil, ""), "", "clip.exe"},
		{"mac", fakeEnv("darwin", []string{"pbcopy"}, nil, ""), "pbcopy", ""},
		{"mac missing", fakeEnv("darwin", nil, nil, ""), "", "pbcopy"},
		{"wayland first", fakeEnv("linux", []string{"wl-copy", "xclip"}, map[string]string{"WAYLAND_DISPLAY": "w", "DISPLAY": ":0"}, ""), "wl-copy,xclip", ""},
		{"x11", fakeEnv("linux", []string{"xclip", "xsel"}, map[string]string{"DISPLAY": ":0"}, ""), "xclip,xsel", ""},
		{"wsl prefers clip.exe", fakeEnv("linux", []string{"clip.exe", "xclip"}, map[string]string{"DISPLAY": ":0", "WSL_DISTRO_NAME": "Ubuntu"}, ""), "clip.exe,xclip", ""},
		{"wsl via /proc", fakeEnv("linux", []string{"clip.exe"}, nil, "Linux version 5.15 microsoft-standard-WSL2"), "clip.exe", ""},
		{"headless", fakeEnv("linux", []string{"xclip"}, nil, "Linux version 6.1"), "", "no graphical session"},
		{"no tools", fakeEnv("linux", nil, map[string]string{"DISPLAY": ":0"}, ""), "", "install wl-copy"},
		{"display but tools missing wayland", fakeEnv("linux", []string{"xclip"}, map[string]string{"WAYLAND_DISPLAY": "w"}, ""), "", "install wl-copy"},
	}
	for _, c := range cases {
		got, err := Candidates(c.env)
		if c.err != "" {
			if err == nil || !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: want error containing %q, got %v", c.name, c.err, err)
			}
			continue
		}
		if err != nil || names(got) != c.want {
			t.Errorf("%s: got %q, %v want %q", c.name, names(got), err, c.want)
		}
	}
}

func TestEncodeUTF16(t *testing.T) {
	got := encode("aé😀", UTF16LEBOM)
	want := []byte{0xFF, 0xFE, 'a', 0, 0xE9, 0, 0x3D, 0xD8, 0x00, 0xDE}
	if string(got) != string(want) {
		t.Errorf("% x", got)
	}
	if string(encode("é", UTF8)) != "é" {
		t.Error("utf8 passthrough")
	}
}

// fakeBin creates a shell script acting as clipboard utility and returns an
// Exec that resolves it through a controlled PATH.
func fakeBin(t *testing.T, name, script string) (*Exec, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fakes are unix-only")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "captured.txt")
	body := "#!/bin/sh\n" + strings.ReplaceAll(script, "$OUT", out) + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	env := DefaultEnv()
	env.GOOS = "linux"
	env.Getenv = func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}
	env.ReadFile = func(string) ([]byte, error) { return nil, os.ErrNotExist }
	return &Exec{Env: env, Timeout: 2 * time.Second}, out
}

func TestCopySuccess(t *testing.T) {
	c, out := fakeBin(t, "xclip", `cat > "$OUT"`)
	text := "hello ctx-slim\nwith unicode: ação 🚀\n"
	if err := c.Copy(context.Background(), text); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != text {
		t.Errorf("captured %q", b)
	}
}

func TestCopyFailureAndFallbackToNextUtility(t *testing.T) {
	c, _ := fakeBin(t, "xclip", `echo boom >&2; exit 3`)
	err := c.Copy(context.Background(), "SECRET-LOOKING TEXT")
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "xclip") {
		t.Errorf("error should mention the utility and its stderr: %v", err)
	}
	if strings.Contains(err.Error(), "SECRET-LOOKING") {
		t.Error("errors must never contain the copied text")
	}
	// second candidate succeeds
	dir := filepath.Dir(c.Env.mustPath(t, "xclip"))
	os.WriteFile(filepath.Join(dir, "xsel"), []byte("#!/bin/sh\ncat > "+filepath.Join(dir, "xsel.out")+"\n"), 0o755)
	if err := c.Copy(context.Background(), "ok"); err != nil {
		t.Fatalf("should fall back to xsel: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "xsel.out")); string(b) != "ok" {
		t.Errorf("xsel captured %q", b)
	}
}

func (e Env) mustPath(t *testing.T, n string) string {
	p, err := e.LookPath(n)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCopyTimeout(t *testing.T) {
	c, _ := fakeBin(t, "xclip", "exec sleep 10")
	c.Timeout = 200 * time.Millisecond
	start := time.Now()
	err := c.Copy(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("want timeout error, got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("timeout was not enforced")
	}
}

func TestCopyDoesNotHangOnBackgroundingUtility(t *testing.T) {
	c, _ := fakeBin(t, "xclip", `cat > /dev/null; (sleep 5 &) ; exit 0`)
	start := time.Now()
	if err := c.Copy(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("Copy must not wait for a forked background process")
	}
}

func TestCopyUnavailable(t *testing.T) {
	c := &Exec{Env: fakeEnv("linux", nil, nil, "")}
	if err := c.Copy(context.Background(), "x"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("%v", err)
	}
	var _ Clipboard = c
}

func TestCopyHonoursCancellation(t *testing.T) {
	c, _ := fakeBin(t, "xclip", "exec sleep 10")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if err := c.Copy(ctx, "x"); err == nil {
		t.Error("cancelled copy must fail")
	}
}
