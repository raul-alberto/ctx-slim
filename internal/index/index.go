// Package index reads the scanned files once, redacts secrets, runs the
// language analyzers and builds a compact term index used for ranking. Full
// file contents are not retained; selected files are re-read on demand.
package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/raul-alberto/ctx-slim/internal/discovery"
	"github.com/raul-alberto/ctx-slim/internal/language"
	"github.com/raul-alberto/ctx-slim/internal/security"
)

const maxTermsPerFile = 5000

// Entry is the analysis of one file.
type Entry struct {
	File     discovery.File
	Analysis *language.FileAnalysis
	Terms    map[string]uint16 // normalised content terms with capped counts
	Findings []security.Finding
	// Hash is the SHA-256 of the redacted content that was analysed and ranked.
	// Load compares against it to detect files that change after indexing. It is
	// deliberately computed over redacted text, never over the original bytes.
	Hash [sha256.Size]byte
}

// ErrFileChanged is returned (wrapped) by Load when the redacted content of a
// file no longer matches what was analysed during indexing.
var ErrFileChanged = errors.New("file changed since it was indexed")

// Index is the searchable view of a repository.
type Index struct {
	Root        string
	Entries     []*Entry
	ByPath      map[string]*Entry
	DF          map[string]int // document frequency per term
	Skipped     []discovery.Skip
	SkipCounts  map[string]int
	Warnings    []string
	BytesRead   int64
	registry    *language.Registry
	maxFileSize int64
}

// Options configure Build.
type Options struct {
	MaxFileSize  int64
	MaxScanBytes int64
	Workers      int
}

type result struct {
	entry *Entry
	skip  *discovery.Skip
	bytes int64
}

// Build analyses scan.Files. Output order follows scan.Files, so it is
// deterministic regardless of worker scheduling.
func Build(ctx context.Context, scan *discovery.Result, reg *language.Registry, opts Options) (*Index, error) {
	// Fail fast on an already cancelled context. Inside the dispatch loop below
	// the ctx.Done() and jobs-send cases can both be ready, and Go picks one at
	// random, so that check alone cannot guarantee an error here.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ix := &Index{
		Root: scan.Root, ByPath: map[string]*Entry{}, DF: map[string]int{},
		SkipCounts: map[string]int{}, registry: reg, maxFileSize: opts.MaxFileSize,
	}
	files := scan.Files
	if opts.MaxScanBytes > 0 {
		var total int64
		for i, f := range files {
			total += f.Size
			if total > opts.MaxScanBytes {
				for _, rest := range files[i:] {
					ix.addSkip(rest.Path, discovery.SkipScanBytes)
				}
				ix.Warnings = append(ix.Warnings, "total scan size limit reached; later files were not analysed (raise --max-scan-bytes)")
				files = files[:i]
				break
			}
		}
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
	}
	results := make([]result, len(files))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = ix.process(files[i])
			}
		}()
	}
	var cerr error
feed:
	for i := range files {
		select {
		case <-ctx.Done():
			cerr = ctx.Err()
			break feed
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()
	if cerr != nil {
		return nil, cerr
	}
	for _, r := range results {
		ix.BytesRead += r.bytes
		if r.skip != nil {
			ix.addSkip(r.skip.Path, r.skip.Reason)
			continue
		}
		if r.entry == nil {
			continue
		}
		ix.Entries = append(ix.Entries, r.entry)
		ix.ByPath[r.entry.File.Path] = r.entry
		for t := range r.entry.Terms {
			ix.DF[t]++
		}
		for _, w := range r.entry.Analysis.Warnings {
			ix.Warnings = append(ix.Warnings, r.entry.File.Path+": "+w)
		}
	}
	return ix, nil
}

func (ix *Index) addSkip(path, reason string) {
	ix.SkipCounts[reason]++
	if len(ix.Skipped) < 500 {
		ix.Skipped = append(ix.Skipped, discovery.Skip{Path: path, Reason: reason})
	}
}

// load reads, sanitises and redacts a file. It returns ok=false for content
// that must be skipped (binary).
func (ix *Index) load(rel string) (text string, findings []security.Finding, size int64, err error) {
	raw, err := discovery.ReadFile(ix.Root, rel, ix.maxFileSize)
	if err != nil {
		return "", nil, 0, err
	}
	size = int64(len(raw))
	head := raw
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return "", nil, size, errBinary
	}
	text = string(raw)
	if !utf8.ValidString(text) {
		fixed := strings.ToValidUTF8(text, "\uFFFD")
		bad := strings.Count(fixed, "\uFFFD")
		if bad*10 > len(fixed) {
			return "", nil, size, errBinary
		}
		text = fixed
	}
	text, findings = security.Redact(rel, text)
	return text, findings, size, nil
}

var errBinary = errors.New("binary content")

// Load returns the redacted content of an indexed file, re-reading the disk
// through the same secure loading and redaction path used during indexing
// (root confinement, no symlinks, size limit, binary and UTF-8 handling).
//
// The redacted content is hashed and compared with Entry.Hash. If the file
// changed since indexing, Load returns ErrFileChanged and no content, so text
// that was never analysed or ranked cannot reach the output. The error names
// the file only; it never contains file content.
func (ix *Index) Load(e *Entry) (string, error) {
	text, _, _, err := ix.load(e.File.Path)
	if err != nil {
		return "", err
	}
	if sha256.Sum256([]byte(text)) != e.Hash {
		return "", fmt.Errorf("%w: %s was modified after indexing and was not used; re-run ctx-slim", ErrFileChanged, e.File.Path)
	}
	return text, nil
}

func (ix *Index) process(f discovery.File) result {
	text, findings, size, err := ix.load(f.Path)
	if err != nil {
		reason := discovery.SkipUnreadable
		switch {
		case errors.Is(err, errBinary):
			reason = discovery.SkipBinary
		case errors.Is(err, discovery.ErrTooLarge):
			reason = discovery.SkipTooLarge
		}
		return result{skip: &discovery.Skip{Path: f.Path, Reason: reason}, bytes: size}
	}
	fa, aerr := ix.registry.For(f.Path).Analyze(f.Path, []byte(text))
	if aerr != nil || fa == nil {
		fa, _ = language.Generic{}.Analyze(f.Path, []byte(text))
		fa.Warnings = append(fa.Warnings, "analyzer failed; fell back to text analysis")
	}
	if fa.Generated {
		return result{skip: &discovery.Skip{Path: f.Path, Reason: discovery.SkipGenerated}, bytes: size}
	}
	// text is already redacted here; hash that, never the original bytes.
	e := &Entry{File: f, Analysis: fa, Findings: findings, Terms: map[string]uint16{}, Hash: sha256.Sum256([]byte(text))}
	for _, tok := range Words(text) {
		if len(e.Terms) >= maxTermsPerFile {
			break
		}
		for _, t := range Terms(tok) {
			if c := e.Terms[t]; c < 65535 {
				if c == 0 && len(e.Terms) >= maxTermsPerFile {
					continue
				}
				e.Terms[t] = c + 1
			}
		}
	}
	return result{entry: e, bytes: size}
}
