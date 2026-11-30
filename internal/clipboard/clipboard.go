// Package clipboard copies text to the system clipboard by launching a fixed
// set of OS utilities (clip.exe, pbcopy, wl-copy, xclip, xsel). No shell is
// involved and no user-controlled data ever becomes part of a command line.
package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
)

// Clipboard copies text.
type Clipboard interface {
	Copy(ctx context.Context, text string) error
}

// ErrUnavailable means no usable clipboard utility exists.
var ErrUnavailable = errors.New("no supported clipboard utility available")

// Encoding of the text written to the utility's stdin.
type Encoding int

// Encodings.
const (
	UTF8 Encoding = iota
	UTF16LEBOM
)

// Command is one clipboard utility invocation.
type Command struct {
	Name     string
	Args     []string
	Encoding Encoding
	Env      []string
}

// Env abstracts the OS facts used for detection (injectable for tests).
type Env struct {
	GOOS     string
	LookPath func(string) (string, error)
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
}

// DefaultEnv returns the real environment.
func DefaultEnv() Env {
	return Env{GOOS: runtime.GOOS, LookPath: exec.LookPath, Getenv: os.Getenv, ReadFile: os.ReadFile}
}

func isWSL(e Env) bool {
	if e.Getenv("WSL_DISTRO_NAME") != "" || e.Getenv("WSL_INTEROP") != "" {
		return true
	}
	if b, err := e.ReadFile("/proc/version"); err == nil {
		return strings.Contains(strings.ToLower(string(b)), "microsoft")
	}
	return false
}

// Candidates lists usable commands in preference order. The returned error
// explains what is missing when the list is empty.
func Candidates(e Env) ([]Command, error) {
	has := func(n string) bool { _, err := e.LookPath(n); return err == nil }
	var cmds []Command
	switch e.GOOS {
	case "windows":
		if has("clip.exe") {
			cmds = append(cmds, Command{Name: "clip.exe", Encoding: UTF16LEBOM})
		}
		if len(cmds) == 0 {
			return nil, fmt.Errorf("%w: clip.exe was not found on PATH", ErrUnavailable)
		}
	case "darwin":
		if has("pbcopy") {
			cmds = append(cmds, Command{Name: "pbcopy", Env: []string{"LC_CTYPE=UTF-8"}})
		}
		if len(cmds) == 0 {
			return nil, fmt.Errorf("%w: pbcopy was not found on PATH", ErrUnavailable)
		}
	default:
		wsl := isWSL(e)
		if wsl && has("clip.exe") {
			cmds = append(cmds, Command{Name: "clip.exe", Encoding: UTF16LEBOM})
		}
		wayland := e.Getenv("WAYLAND_DISPLAY") != ""
		x11 := e.Getenv("DISPLAY") != ""
		if wayland && has("wl-copy") {
			cmds = append(cmds, Command{Name: "wl-copy"})
		}
		if x11 && has("xclip") {
			cmds = append(cmds, Command{Name: "xclip", Args: []string{"-selection", "clipboard"}})
		}
		if x11 && has("xsel") {
			cmds = append(cmds, Command{Name: "xsel", Args: []string{"--clipboard", "--input"}})
		}
		if len(cmds) == 0 {
			if !wayland && !x11 && !wsl {
				return nil, fmt.Errorf("%w: no graphical session detected (WAYLAND_DISPLAY and DISPLAY are unset)", ErrUnavailable)
			}
			return nil, fmt.Errorf("%w: install wl-copy (Wayland) or xclip/xsel (X11)", ErrUnavailable)
		}
	}
	return cmds, nil
}

func encode(text string, enc Encoding) []byte {
	if enc != UTF16LEBOM {
		return []byte(text)
	}
	u := utf16.Encode([]rune(text))
	out := make([]byte, 0, 2+len(u)*2)
	out = append(out, 0xFF, 0xFE)
	for _, c := range u {
		out = append(out, byte(c), byte(c>>8))
	}
	return out
}

// Exec is the production Clipboard.
type Exec struct {
	Env     Env
	Timeout time.Duration
}

// New returns a Clipboard using the real environment and a 5s timeout.
func New() *Exec { return &Exec{Env: DefaultEnv(), Timeout: 5 * time.Second} }

type capped struct{ buf bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := 512 - c.buf.Len(); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		c.buf.Write(p[:room])
	}
	return len(p), nil
}

// Copy tries each candidate until one succeeds. The text never appears in
// returned errors.
func (c *Exec) Copy(ctx context.Context, text string) error {
	cmds, err := Candidates(c.Env)
	if err != nil {
		return err
	}
	var errs []string
	for _, cmd := range cmds {
		if err := c.run(ctx, cmd, text); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", cmd.Name, err))
			continue
		}
		return nil
	}
	return fmt.Errorf("clipboard copy failed (%s)", strings.Join(errs, "; "))
}

func (c *Exec) run(ctx context.Context, cmd Command, text string) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	path, err := c.Env.LookPath(cmd.Name)
	if err != nil {
		return err
	}
	p := exec.CommandContext(ctx, path, cmd.Args...)
	p.Stdin = bytes.NewReader(encode(text, cmd.Encoding))
	var stderr capped
	p.Stderr = &stderr
	p.Stdout = io.Discard
	// xclip/wl-copy fork a background process that keeps the pipes open;
	// WaitDelay stops Wait from blocking on them.
	p.WaitDelay = time.Second
	if len(cmd.Env) > 0 {
		p.Env = append(os.Environ(), cmd.Env...)
	}
	err = p.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the utility exited successfully but a forked child kept the pipes open
	}
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("timed out after %s", timeout)
		}
		msg := strings.TrimSpace(stderr.buf.String())
		if msg != "" {
			return fmt.Errorf("%v (%s)", err, msg)
		}
		return err
	}
	return nil
}
