// Package discovery walks a repository safely and cheaply. It only collects
// metadata: it never reads file contents, never follows symbolic links and
// never leaves the repository root.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/ignore"
	"github.com/raul-alberto/ctx-slim/internal/language"
	"github.com/raul-alberto/ctx-slim/internal/security"
)

// Skip reasons. They are shown to users in the "Excluded Information" section.
const (
	SkipDefaultDir = "default-excluded directory"
	SkipIgnored    = "matched .ctx-slimignore"
	SkipExcluded   = "matched --exclude"
	SkipSensitive  = "sensitive file (may contain secrets)"
	SkipBinary     = "binary, media or archive file"
	SkipGenerated  = "generated file"
	SkipData       = "data or log file"
	SkipTooLarge   = "larger than the file size limit"
	SkipSymlink    = "symbolic link (not followed)"
	SkipUnreadable = "unreadable (permission or I/O error)"
	SkipDepth      = "beyond the directory depth limit"
	SkipNotRegular = "not a regular file"
	SkipFileLimit  = "beyond the file count limit"
	SkipScanBytes  = "beyond the total scan size limit"
)

// DefaultExcludedDirs are skipped unless re-included with --include.
var DefaultExcludedDirs = []string{
	".git", ".hg", ".svn", "node_modules", "vendor", "dist", "build", "target",
	"coverage", ".next", ".nuxt", ".venv", "venv", "__pycache__", ".idea",
	".cache", ".vscode", ".gradle", ".tox", ".mypy_cache", ".pytest_cache",
}

const maxSkipSamples = 500

// File is metadata about one candidate file.
type File struct {
	Path     string // slash separated, relative to the root
	Size     int64
	Ext      string
	Language string
	Kind     language.FileKind
	IsTest   bool
}

// Skip records why something was not scanned.
type Skip struct {
	Path   string
	Reason string
	Dir    bool
}

// Options configure a scan.
type Options struct {
	Root        string
	Ignore      *ignore.Matcher // .ctx-slimignore
	Exclude     *ignore.Matcher // --exclude
	Include     *ignore.Matcher // --include (re-includes excluded paths)
	IncludeRaw  []string        // raw --include patterns
	MaxFileSize int64
	MaxFiles    int
	MaxDepth    int
}

// Result is the outcome of a scan.
type Result struct {
	Root       string // resolved absolute root; used internally, never printed
	Files      []File
	Skipped    []Skip // bounded sample
	SkipCounts map[string]int
	Truncated  bool
	Warnings   []string
}

func (r *Result) skip(rel, reason string, dir bool) {
	r.SkipCounts[reason]++
	if len(r.Skipped) < maxSkipSamples {
		r.Skipped = append(r.Skipped, Skip{Path: rel, Reason: reason, Dir: dir})
	}
}

// Scan walks opts.Root. Output order is deterministic (lexical).
func Scan(ctx context.Context, opts Options) (*Result, error) {
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return nil, err
	}
	s := &scanner{opts: opts, res: &Result{Root: root, SkipCounts: map[string]int{}}}
	s.defaultDirs = map[string]bool{}
	for _, d := range DefaultExcludedDirs {
		s.defaultDirs[d] = true
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		return s.visit(rel, d, werr)
	})
	if err != nil {
		return nil, err
	}
	return s.res, nil
}

// ResolveRoot returns the absolute, symlink-resolved directory for root.
func ResolveRoot(root string) (string, error) {
	if root == "" {
		root = "."
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("cannot access root directory %q: %w", root, errors.Unwrap(err))
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("root %q is not a directory", root)
	}
	return resolved, nil
}

type scanner struct {
	opts        Options
	res         *Result
	defaultDirs map[string]bool
}

// excludedBy returns the reason a path is excluded by default dirs, the ignore
// file or --exclude, or "".
func (s *scanner) excludedBy(rel string, isDir bool) string {
	segs := strings.Split(rel, "/")
	n := len(segs)
	if !isDir {
		n--
	}
	for _, sg := range segs[:n] {
		if s.defaultDirs[sg] {
			return SkipDefaultDir
		}
	}
	if s.opts.Ignore.MatchPath(rel, isDir) {
		return SkipIgnored
	}
	if s.opts.Exclude.MatchPath(rel, isDir) {
		return SkipExcluded
	}
	return ""
}

// couldInclude reports whether some --include pattern may match inside dir.
func (s *scanner) couldInclude(rel string) bool {
	base := rel[strings.LastIndexByte(rel, '/')+1:]
	for _, p := range s.opts.IncludeRaw {
		p = strings.TrimLeft(strings.TrimPrefix(p, "!"), "/")
		if strings.HasPrefix(p, "*") || strings.Contains(p, base) {
			return true
		}
	}
	return false
}

func (s *scanner) visit(rel string, d fs.DirEntry, werr error) error {
	isDir := d != nil && d.IsDir()
	if werr != nil {
		s.res.skip(rel, SkipUnreadable, isDir)
		if isDir {
			return filepath.SkipDir
		}
		return nil
	}
	if d.Type()&fs.ModeSymlink != 0 {
		s.res.skip(rel, SkipSymlink, isDir)
		return nil
	}
	if isDir {
		if s.opts.MaxDepth > 0 && strings.Count(rel, "/")+1 > s.opts.MaxDepth {
			s.res.skip(rel, SkipDepth, true)
			return filepath.SkipDir
		}
		if reason := s.excludedBy(rel, true); reason != "" && !s.couldInclude(rel) {
			s.res.skip(rel, reason, true)
			return filepath.SkipDir
		}
		return nil
	}
	if !d.Type().IsRegular() {
		s.res.skip(rel, SkipNotRegular, false)
		return nil
	}
	if reason := s.excludedBy(rel, false); reason != "" {
		if s.opts.Include == nil || !s.opts.Include.MatchPath(rel, false) {
			s.res.skip(rel, reason, false)
			return nil
		}
	}
	if sensitive, _ := security.IsSensitivePath(rel); sensitive {
		s.res.skip(rel, SkipSensitive, false) // never overridable
		return nil
	}
	cls := language.Classify(rel)
	switch cls.Kind {
	case language.FileBinary:
		s.res.skip(rel, SkipBinary, false)
		return nil
	case language.FileGenerated:
		s.res.skip(rel, SkipGenerated, false)
		return nil
	case language.FileData:
		s.res.skip(rel, SkipData, false)
		return nil
	}
	info, err := d.Info()
	if err != nil {
		s.res.skip(rel, SkipUnreadable, false)
		return nil
	}
	if s.opts.MaxFileSize > 0 && info.Size() > s.opts.MaxFileSize {
		s.res.skip(rel, SkipTooLarge, false)
		return nil
	}
	if s.opts.MaxFiles > 0 && len(s.res.Files) >= s.opts.MaxFiles {
		s.res.Truncated = true
		s.res.skip(rel, SkipFileLimit, false)
		return nil
	}
	s.res.Files = append(s.res.Files, File{
		Path: rel, Size: info.Size(), Ext: strings.ToLower(filepath.Ext(rel)),
		Language: cls.Language, Kind: cls.Kind, IsTest: language.IsTestPath(rel),
	})
	return nil
}

// Errors returned by ReadFile.
var (
	ErrUnsafePath = errors.New("path escapes the repository root")
	ErrSymlink    = errors.New("refusing to read through a symbolic link")
	ErrTooLarge   = errors.New("file exceeds the size limit")
	ErrNotRegular = errors.New("not a regular file")
)

// ReadFile reads a file below root safely: the relative path must be local,
// no component may be a symbolic link and the size is bounded by maxSize.
func ReadFile(root, rel string, maxSize int64) ([]byte, error) {
	native := filepath.FromSlash(rel)
	if rel == "" || strings.ContainsRune(rel, 0) || !filepath.IsLocal(native) {
		return nil, ErrUnsafePath
	}
	cur := root
	for _, seg := range strings.Split(native, string(filepath.Separator)) {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, ErrSymlink
		}
	}
	f, err := os.Open(cur)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	if maxSize > 0 && fi.Size() > maxSize {
		return nil, ErrTooLarge
	}
	limit := maxSize
	if limit <= 0 {
		limit = fi.Size()
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}
