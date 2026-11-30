// Package pipeline wires the stages together: discovery, indexing, ranking,
// graph expansion, extraction, budgeted packing and rendering. It contains no
// terminal output and no clipboard access.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/config"
	"github.com/raul-alberto/ctx-slim/internal/discovery"
	"github.com/raul-alberto/ctx-slim/internal/extraction"
	"github.com/raul-alberto/ctx-slim/internal/graph"
	"github.com/raul-alberto/ctx-slim/internal/ignore"
	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/language"
	"github.com/raul-alberto/ctx-slim/internal/language/golang"
	"github.com/raul-alberto/ctx-slim/internal/packing"
	"github.com/raul-alberto/ctx-slim/internal/ranking"
	"github.com/raul-alberto/ctx-slim/internal/rendering"
	"github.com/raul-alberto/ctx-slim/internal/security"
	"github.com/raul-alberto/ctx-slim/internal/tokenizer"
)

// IgnoreFile is the project level ignore file name.
const IgnoreFile = ".ctx-slimignore"

// UsageError marks problems caused by invalid user input.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// TaskTooLargeError is returned when the task alone exceeds the budget.
type TaskTooLargeError struct{ Tokens, Budget int }

func (e *TaskTooLargeError) Error() string {
	return fmt.Sprintf("the task description alone is about %d tokens, which exceeds the budget of %d; shorten the task or raise --budget", e.Tokens, e.Budget)
}

// BudgetTooSmallError is returned when even a content-free package is too big.
type BudgetTooSmallError struct{ Needed, Budget int }

func (e *BudgetTooSmallError) Error() string {
	return fmt.Sprintf("a minimal package needs about %d tokens, which exceeds the budget of %d; raise --budget", e.Needed, e.Budget)
}

// Result is everything produced by Run.
type Result struct {
	Doc        *rendering.Document
	Output     string
	Stats      tokenizer.Stats
	Task       *ranking.Task
	Selected   []*ranking.Scored
	NearMiss   []*ranking.Scored
	Related    []graph.Related
	Pack       packing.Result
	Scan       *discovery.Result
	Index      *index.Index
	TaskTokens int
	Warnings   []string
}

// Run executes the full pipeline for taskText.
func Run(ctx context.Context, opts config.Options, version, taskText string) (*Result, error) {
	est := tokenizer.Heuristic{}
	res := &Result{}

	taskText, tfind := security.Redact("task.txt", strings.TrimSpace(taskText))
	if len(tfind) > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d potential secret(s) in the task text were redacted", len(tfind)))
	}
	res.TaskTokens = est.Estimate(taskText)
	if res.TaskTokens > opts.Budget {
		return nil, &TaskTooLargeError{Tokens: res.TaskTokens, Budget: opts.Budget}
	}

	root, err := discovery.ResolveRoot(opts.Root)
	if err != nil {
		return nil, &UsageError{Msg: err.Error()}
	}
	dopts := discovery.Options{Root: root, MaxFileSize: opts.MaxFileSize, MaxFiles: opts.MaxFiles, MaxDepth: opts.MaxDirDepth, IncludeRaw: opts.Include}
	if data, rerr := discovery.ReadFile(root, IgnoreFile, 1<<20); rerr == nil {
		m, errs := ignore.Parse(string(data))
		dopts.Ignore = m
		for _, e := range errs {
			res.Warnings = append(res.Warnings, IgnoreFile+": "+e.Error())
		}
	}
	var perrs []error
	if dopts.Exclude, perrs = ignore.FromPatterns(opts.Exclude); len(perrs) > 0 {
		return nil, &UsageError{Msg: "invalid --exclude pattern: " + perrs[0].Error()}
	}
	if dopts.Include, perrs = ignore.FromPatterns(opts.Include); len(perrs) > 0 {
		return nil, &UsageError{Msg: "invalid --include pattern: " + perrs[0].Error()}
	}

	scan, err := discovery.Scan(ctx, dopts)
	if err != nil {
		return nil, err
	}
	if scan.Truncated {
		res.Warnings = append(res.Warnings, fmt.Sprintf("file count limit (%d) reached; some files were not scanned (raise --max-files)", opts.MaxFiles))
	}
	reg := language.NewRegistry(golang.New())
	ix, err := index.Build(ctx, scan, reg, index.Options{MaxFileSize: opts.MaxFileSize, MaxScanBytes: opts.MaxScanBytes})
	if err != nil {
		return nil, err
	}
	res.Scan, res.Index = scan, ix
	res.Warnings = append(res.Warnings, ix.Warnings...)

	paths := make([]string, len(ix.Entries))
	for i, e := range ix.Entries {
		paths[i] = e.File.Path
	}
	task := ranking.ParseTask(taskText, paths)
	res.Task = task
	taskText = task.Text
	ranked := ranking.Rank(ix, task)
	res.Selected, res.NearMiss = ranking.Select(ranked, opts.TopFiles)

	module := graph.ReadModulePath(ix)
	g := graph.Build(ix, module)
	if opts.Depth > 0 {
		res.Related = g.Expand(res.Selected, opts.Depth, 20)
	} else {
		res.Related = g.Expand(res.Selected, 0, 0) // tests only
	}

	sections, ewarn := extraction.Build(extraction.Input{Index: ix, Selected: res.Selected, Related: res.Related, Task: task},
		extraction.Options{Mode: opts.Mode, ContextLines: opts.ContextLines, Est: est})
	res.Warnings = append(res.Warnings, ewarn...)

	b := &docBuilder{opts: opts, version: version, res: res, g: g, module: module, ranked: ranked, taskText: taskText}
	if err := b.fit(sections, est); err != nil {
		return nil, err
	}
	return res, nil
}

type docBuilder struct {
	opts     config.Options
	version  string
	res      *Result
	g        *graph.Graph
	module   string
	ranked   []*ranking.Scored
	taskText string
}

func (b *docBuilder) render(d *rendering.Document) (string, error) {
	if b.opts.Format == config.FormatJSON {
		return rendering.JSON(d)
	}
	return rendering.Markdown(d), nil
}

type attempt struct {
	doc   *rendering.Document
	out   string
	pk    packing.Result
	total int
	ok    bool
}

// try packs with a content budget, renders, and measures the complete output.
func (b *docBuilder) try(sections []extraction.Section, est tokenizer.Estimator, content int, compact bool) (attempt, error) {
	pk := packing.Select(sections, content)
	doc := b.build(pk, compact)
	var out string
	var err error
	for k := 0; k < 3; k++ { // the token count is part of the text; let it settle
		if out, err = b.render(doc); err != nil {
			return attempt{}, err
		}
		n := est.Estimate(out)
		if n == doc.Tokens {
			break
		}
		doc.Tokens = n
	}
	total := est.Estimate(out)
	return attempt{doc: doc, out: out, pk: pk, total: total, ok: total <= b.opts.Budget}, nil
}

// search finds the largest content budget whose complete rendering (metadata,
// decisions, notes and all) still fits the overall budget.
func (b *docBuilder) search(sections []extraction.Section, est tokenizer.Estimator, compact bool) (attempt, error) {
	var best attempt
	lo, hi := 0, b.opts.Budget
	for lo <= hi {
		mid := (lo + hi) / 2
		a, err := b.try(sections, est, mid, compact)
		if err != nil {
			return attempt{}, err
		}
		if a.ok {
			best, lo = a, mid+1
		} else {
			hi = mid - 1
		}
	}
	return best, nil
}

// fit chooses between the detailed and the compact variant of the fixed
// sections (decisions, relationships, exclusions) so that as much source as
// possible fits while the complete output stays within the budget.
func (b *docBuilder) fit(sections []extraction.Section, est tokenizer.Estimator) error {
	full, err := b.search(sections, est, false)
	if err != nil {
		return err
	}
	compact, err := b.search(sections, est, true)
	if err != nil {
		return err
	}
	pick := full
	switch {
	case !full.ok:
		pick = compact
	case compact.ok && full.pk.Used*10 < compact.pk.Used*8:
		pick = compact
	}
	if !pick.ok {
		min, err := b.try(sections, est, 0, true)
		if err != nil {
			return err
		}
		return &BudgetTooSmallError{Needed: min.total, Budget: b.opts.Budget}
	}
	b.res.Doc, b.res.Output, b.res.Pack = pick.doc, pick.out, pick.pk
	b.res.Stats = tokenizer.Measure(est, pick.out)
	return nil
}

func (b *docBuilder) build(pk packing.Result, compact bool) *rendering.Document {
	res := b.res
	doc := &rendering.Document{
		Version: b.version, Task: b.taskText, Mode: string(b.opts.Mode), Budget: b.opts.Budget,
		Estimator: "heuristic-v1", FilesScanned: len(res.Index.Entries), FilesSelected: len(res.Selected),
		Confidence: ranking.Confidence(res.Selected), Blocks: pk.Blocks, Compact: compact,
	}
	structural, text := false, false
	for _, s := range res.Selected {
		if s.Entry.Analysis.Structural {
			structural = true
		} else {
			text = true
		}
	}
	switch {
	case structural && text:
		doc.Analysis = "Go AST + generic text fallback"
	case structural:
		doc.Analysis = "Go AST (structural)"
	case text:
		doc.Analysis = "generic text fallback (no structural analysis)"
	default:
		doc.Analysis = "Go AST + generic text fallback (no files selected)"
	}
	for _, blk := range pk.Blocks {
		if blk.Category != extraction.CatRoutes && blk.Title != "package" && (blk.Level == "signature" || blk.Level == "full") {
			doc.SymbolsIncluded++
		}
	}

	// warnings
	switch doc.Confidence {
	case "none":
		doc.Warnings = append(doc.Warnings, "no file reached the relevance threshold")
	case "low":
		doc.Warnings = append(doc.Warnings, "low confidence: no strong match (no explicit path, diagnostic or exact symbol); review the selection")
	}
	if res.Scan.Truncated {
		doc.Warnings = append(doc.Warnings, "scan was truncated by the file count limit")
	}
	if !compact {
		for _, s := range res.Selected {
			for _, w := range s.Entry.Analysis.Warnings {
				doc.Warnings = append(doc.Warnings, s.Entry.File.Path+": "+w)
			}
		}
	}

	b.decisions(doc, pk)
	b.overview(doc, pk)
	b.excluded(doc, pk, compact)
	b.security(doc, pk)
	return doc
}

func (b *docBuilder) decisions(doc *rendering.Document, pk packing.Result) {
	for _, s := range b.res.Selected {
		reasons := s.ReasonTexts()
		var syms []string
		for _, f := range s.Focus {
			syms = append(syms, "`"+s.Entry.Analysis.Symbols[f.Sym].FullName()+"`")
		}
		if len(syms) > 0 {
			if len(syms) > 6 {
				syms = append(syms[:6], "…")
			}
			reasons = append(reasons, "Relevant symbols: "+strings.Join(syms, ", ")+".")
		}
		doc.Decisions = append(doc.Decisions, rendering.FileDecision{Path: s.Entry.File.Path, Score: s.Score, Reasons: reasons})
	}
	chosen := map[string]bool{}
	for _, blk := range pk.Blocks {
		chosen[fmt.Sprintf("%s:%d", blk.File, blk.Line)] = true
	}
	byFile := map[string][]string{}
	var order []string
	for _, r := range b.res.Related {
		sym := r.Entry.Analysis.Symbols[r.Sym]
		if !chosen[fmt.Sprintf("%s:%d", r.Entry.File.Path, sym.StartLine)] {
			continue
		}
		p := r.Entry.File.Path
		if _, ok := byFile[p]; !ok {
			order = append(order, p)
		}
		byFile[p] = append(byFile[p], fmt.Sprintf("`%s` is %s.", sym.FullName(), r.Via))
	}
	for _, p := range order {
		doc.Decisions = append(doc.Decisions, rendering.FileDecision{Path: p, Related: true, Reasons: byFile[p]})
	}
}

func (b *docBuilder) overview(doc *rendering.Document, pk packing.Result) {
	if b.module != "" {
		doc.Overview = append(doc.Overview, fmt.Sprintf("- Module: `%s` (Go)", b.module))
	}
	langs := map[string]int{}
	for _, e := range b.res.Index.Entries {
		langs[e.File.Language]++
	}
	type lc struct {
		l string
		n int
	}
	var ls []lc
	for l, n := range langs {
		ls = append(ls, lc{l, n})
	}
	sort.Slice(ls, func(i, j int) bool {
		if ls[i].n != ls[j].n {
			return ls[i].n > ls[j].n
		}
		return ls[i].l < ls[j].l
	})
	var parts []string
	for _, x := range ls {
		parts = append(parts, fmt.Sprintf("%s (%d)", x.l, x.n))
	}
	if len(parts) > 0 {
		doc.Overview = append(doc.Overview, "- Languages scanned: "+strings.Join(parts, ", "))
	}
	dirs := map[string][]string{}
	add := func(p string) {
		d := path.Dir(p)
		for _, f := range dirs[d] {
			if f == path.Base(p) {
				return
			}
		}
		dirs[d] = append(dirs[d], path.Base(p))
	}
	for _, s := range b.res.Selected {
		add(s.Entry.File.Path)
	}
	for _, blk := range pk.Blocks {
		if blk.File != "" {
			add(blk.File)
		}
	}
	var dn []string
	for d := range dirs {
		dn = append(dn, d)
	}
	sort.Strings(dn)
	if len(dn) > 0 {
		doc.Overview = append(doc.Overview, "- Relevant structure:")
	}
	for _, d := range dn {
		sort.Strings(dirs[d])
		doc.Overview = append(doc.Overview, fmt.Sprintf("  - `%s/`: %s", d, strings.Join(dirs[d], ", ")))
	}
	if !doc.Compact {
		var goDirs []string
		for _, d := range dn {
			goDirs = append(goDirs, d)
		}
		doc.Relationships = b.g.Describe(goDirs)
	}
}

func (b *docBuilder) excluded(doc *rendering.Document, pk packing.Result, compact bool) {
	counts := map[string]int{}
	samples := map[string][]string{}
	collect := func(c map[string]int, sk []discovery.Skip) {
		for r, n := range c {
			counts[r] += n
		}
		for _, s := range sk {
			if len(samples[s.Reason]) < 3 {
				p := s.Path
				if s.Dir {
					p += "/"
				}
				samples[s.Reason] = append(samples[s.Reason], p)
			}
		}
	}
	collect(b.res.Scan.SkipCounts, b.res.Scan.Skipped)
	collect(b.res.Index.SkipCounts, b.res.Index.Skipped)
	var reasons []string
	for r := range counts {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	for _, r := range reasons {
		line := fmt.Sprintf("%s: %d", r, counts[r])
		if !compact && len(samples[r]) > 0 {
			line += " (e.g. " + strings.Join(samples[r], ", ") + ")"
		}
		doc.Excluded = append(doc.Excluded, line)
	}
	if len(pk.Dropped) > 0 {
		var ds []string
		for i, d := range pk.Dropped {
			if i >= 6 || compact {
				break
			}
			ds = append(ds, d.File+":"+d.Title)
		}
		line := fmt.Sprintf("%d lower-priority item(s) omitted to stay within the %d-token budget", len(pk.Dropped), b.opts.Budget)
		if len(ds) > 0 {
			line += " (e.g. " + strings.Join(ds, ", ") + ")"
		}
		doc.Excluded = append(doc.Excluded, line)
	}
	if !compact {
		if n := len(b.res.NearMiss); n > 0 {
			var ps []string
			for i, s := range b.res.NearMiss {
				if i >= 5 {
					break
				}
				ps = append(ps, fmt.Sprintf("%s (score %d)", s.Entry.File.Path, s.Score))
			}
			doc.Excluded = append(doc.Excluded, "Lower-ranked files not selected: "+strings.Join(ps, ", "))
		}
		if len(b.res.Task.Unresolved) > 0 {
			u := b.res.Task.Unresolved
			if len(u) > 5 {
				u = u[:5]
			}
			doc.Excluded = append(doc.Excluded, "Paths mentioned in the task but not found in the scanned files: "+strings.Join(u, ", "))
		}
	}
	if len(doc.Excluded) == 0 {
		doc.Excluded = append(doc.Excluded, "nothing notable was excluded")
	}
}

func (b *docBuilder) security(doc *rendering.Document, pk packing.Result) {
	for _, s := range b.res.Selected {
		doc.Security = append(doc.Security, secNote(s.Entry)...)
	}
	shown := map[string]bool{}
	for _, s := range b.res.Selected {
		shown[s.Entry.File.Path] = true
	}
	for _, blk := range pk.Blocks {
		if blk.File == "" || shown[blk.File] {
			continue
		}
		shown[blk.File] = true
		if e := b.res.Index.ByPath[blk.File]; e != nil {
			doc.Security = append(doc.Security, secNote(e)...)
		}
	}
	if n := b.res.Scan.SkipCounts[discovery.SkipSensitive]; n > 0 {
		doc.Security = append(doc.Security, fmt.Sprintf("%d sensitive file(s) (such as .env or key files) were excluded without being read.", n))
	}
	if len(doc.Security) > 0 {
		doc.Security = append(doc.Security, "Secret detection is best-effort; review this package before sharing it.")
	}
}

func secNote(e *index.Entry) []string {
	if len(e.Findings) == 0 {
		return nil
	}
	rules := map[string]bool{}
	var lines []string
	for _, f := range e.Findings {
		rules[f.Rule] = true
		if len(lines) < 5 {
			lines = append(lines, fmt.Sprint(f.Line))
		}
	}
	var rs []string
	for r := range rules {
		rs = append(rs, r)
	}
	sort.Strings(rs)
	return []string{fmt.Sprintf("`%s`: %d potential secret value(s) replaced with %s (rules: %s; lines: %s).",
		e.File.Path, len(e.Findings), security.Placeholder, strings.Join(rs, ", "), strings.Join(lines, ", "))}
}

// ErrNoTask is returned by callers that require a task.
var ErrNoTask = errors.New("no task provided")
