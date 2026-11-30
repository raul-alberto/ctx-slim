// Package config holds the validated options shared by the ctx-slim commands.
package config

import (
	"fmt"
	"strings"
)

// Mode selects how much source is extracted.
type Mode string

// Extraction modes.
const (
	ModeSkeleton Mode = "skeleton"
	ModeBalanced Mode = "balanced"
	ModeFull     Mode = "full"
)

// Format selects the output format.
type Format string

// Output formats.
const (
	FormatMarkdown Format = "markdown"
	FormatJSON     Format = "json"
)

// Defaults.
const (
	DefaultBudget       = 8000
	DefaultContextLines = 10
	DefaultDepth        = 1
	DefaultTopFiles     = 8
	DefaultMaxFileSize  = 512 * 1024
	DefaultMaxFiles     = 20000
	DefaultMaxDirDepth  = 40
	DefaultMaxScanBytes = 256 * 1024 * 1024
	MinBudget           = 300
)

// Options are the settings for a pack or plan run.
type Options struct {
	Root         string
	Task         string
	TaskFile     string
	Budget       int
	Mode         Mode
	ContextLines int
	Depth        int
	TopFiles     int
	Include      []string
	Exclude      []string
	Format       Format
	Out          string
	Stdout       bool
	NoClipboard  bool
	Verbose      bool
	MaxFileSize  int64
	MaxFiles     int
	MaxDirDepth  int
	MaxScanBytes int64
}

// Default returns Options populated with defaults.
func Default() Options {
	return Options{
		Root: ".", Budget: DefaultBudget, Mode: ModeBalanced, ContextLines: DefaultContextLines,
		Depth: DefaultDepth, TopFiles: DefaultTopFiles, Format: FormatMarkdown,
		MaxFileSize: DefaultMaxFileSize, MaxFiles: DefaultMaxFiles,
		MaxDirDepth: DefaultMaxDirDepth, MaxScanBytes: DefaultMaxScanBytes,
	}
}

// ParseMode validates a mode name.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(strings.ToLower(s)); m {
	case ModeSkeleton, ModeBalanced, ModeFull:
		return m, nil
	}
	return "", fmt.Errorf("invalid --mode %q (use skeleton, balanced or full)", s)
}

// ParseFormat validates a format name.
func ParseFormat(s string) (Format, error) {
	switch f := Format(strings.ToLower(s)); f {
	case FormatMarkdown, FormatJSON:
		return f, nil
	case "md":
		return FormatMarkdown, nil
	}
	return "", fmt.Errorf("invalid --format %q (use markdown or json)", s)
}

// Validate checks numeric ranges and flag combinations.
func (o *Options) Validate() error {
	switch {
	case o.Budget < MinBudget:
		return fmt.Errorf("--budget must be at least %d tokens (got %d)", MinBudget, o.Budget)
	case o.ContextLines < 0 || o.ContextLines > 200:
		return fmt.Errorf("--context-lines must be between 0 and 200 (got %d)", o.ContextLines)
	case o.Depth < 0 || o.Depth > 5:
		return fmt.Errorf("--depth must be between 0 and 5 (got %d)", o.Depth)
	case o.TopFiles < 1 || o.TopFiles > 50:
		return fmt.Errorf("--top-files must be between 1 and 50 (got %d)", o.TopFiles)
	case o.MaxFileSize < 1024:
		return fmt.Errorf("--max-file-size must be at least 1024 bytes")
	case o.MaxFiles < 1:
		return fmt.Errorf("--max-files must be positive")
	case o.MaxDirDepth < 1:
		return fmt.Errorf("--max-depth must be positive")
	case o.MaxScanBytes < 1024:
		return fmt.Errorf("--max-scan-bytes must be at least 1024")
	case o.Task != "" && o.TaskFile != "":
		return fmt.Errorf("use either --task or --task-file, not both")
	}
	return nil
}
