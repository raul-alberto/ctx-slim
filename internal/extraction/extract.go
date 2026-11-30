// Package extraction turns the ranked selection into candidate sections. Each
// section offers several variants (richest first); the packing stage later
// picks the richest variant that fits the token budget. Extraction never
// truncates a declaration silently: partial output is always labelled as an
// excerpt with its line range.
package extraction

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/config"
	"github.com/raul-alberto/ctx-slim/internal/graph"
	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/language"
	"github.com/raul-alberto/ctx-slim/internal/ranking"
	"github.com/raul-alberto/ctx-slim/internal/tokenizer"
)

// Category decides where a block is rendered.
type Category int

// Categories in rendering order.
const (
	CatRoutes Category = iota
	CatSymbols
	CatSource
	CatTests
)

// Variant is one way of presenting a section.
type Variant struct {
	Category Category
	Level    string // "full", "excerpt", "signature", "matches", "routes"
	Title    string
	Text     string
	Tokens   int // estimated cost including rendering overhead
}

// Section is a candidate piece of context.
type Section struct {
	ID       string
	File     string
	Title    string
	Line     int
	FileRank int
	Priority int
	Variants []Variant // richest first
}

// Block is a section variant chosen by the packer.
type Block struct {
	Category Category
	Level    string
	File     string
	Title    string
	Text     string
	Line     int
	FileRank int
	Priority int
}

// Options configure extraction.
type Options struct {
	Mode         config.Mode
	ContextLines int
	MaxBodyLines int
	Est          tokenizer.Estimator
}

// Input is the selection to extract from.
type Input struct {
	Index    *index.Index
	Selected []*ranking.Scored
	Related  []graph.Related
	Task     *ranking.Task
}

const (
	maxSymbolsPerFile = 60
	maxRoutes         = 40
	maxImportsShown   = 12
	relatedBodyLines  = 30
	testBodyLines     = 40
)

type builder struct {
	in    Input
	opt   Options
	lines map[string][]string
	secs  []Section
	warns []string
}

// Build creates the candidate sections for the selection.
func Build(in Input, opt Options) ([]Section, []string) {
	if opt.MaxBodyLines <= 0 {
		opt.MaxBodyLines = 120
	}
	b := &builder{in: in, opt: opt, lines: map[string][]string{}}
	for rank, s := range in.Selected {
		b.addSelected(rank, s)
	}
	b.addRoutes()
	fileRank := map[string]int{}
	for _, s := range in.Selected {
		fileRank[s.Entry.File.Path] = len(fileRank)
	}
	for _, r := range in.Related {
		p := r.Entry.File.Path
		if _, ok := fileRank[p]; !ok {
			fileRank[p] = len(fileRank)
		}
		b.addRelated(fileRank[p], r)
	}
	return b.secs, b.warns
}

func prio(base, score int) int {
	if score > 999 {
		score = 999
	}
	return base*1000 + score
}

func (b *builder) fileLines(e *index.Entry) []string {
	if l, ok := b.lines[e.File.Path]; ok {
		return l
	}
	text, err := b.in.Index.Load(e)
	if err != nil {
		b.warns = append(b.warns, fmt.Sprintf("%s could not be read for extraction (%v)", e.File.Path, err))
		b.lines[e.File.Path] = nil
		return nil
	}
	l := strings.Split(text, "\n")
	if n := len(l); n > 0 && l[n-1] == "" {
		l = l[:n-1]
	}
	b.lines[e.File.Path] = l
	return l
}

func (b *builder) variant(cat Category, level, title, text string) Variant {
	overhead := 3
	switch cat {
	case CatSource, CatTests:
		if level != "signature" {
			overhead = 14
		}
	case CatRoutes:
		overhead = 12
	}
	return Variant{Category: cat, Level: level, Title: title, Text: text, Tokens: b.opt.Est.Estimate(text) + overhead}
}

func (b *builder) add(s Section) {
	if len(s.Variants) > 0 {
		b.secs = append(b.secs, s)
	}
}

func (b *builder) addSelected(rank int, s *ranking.Scored) {
	e := s.Entry
	lines := b.fileLines(e)
	if lines == nil {
		return
	}
	if e.Analysis.Structural {
		b.addGo(rank, s, lines)
	} else {
		b.addText(rank, s, lines)
	}
}

// ---------- structural (Go) files ----------

func (b *builder) addGo(rank int, s *ranking.Scored, lines []string) {
	e, an, rel := s.Entry, s.Entry.Analysis, s.Entry.File.Path
	base := func(n int) int { return prio(n, s.Score) }

	if b.opt.Mode == config.ModeFull {
		b.addFullFile(rank, s, lines)
		return
	}
	if hdr := headerText(an); hdr != "" {
		b.add(Section{ID: rel + "#header", File: rel, Title: "package header", FileRank: rank, Priority: base(4),
			Variants: []Variant{b.variant(CatSymbols, "signature", "package", hdr)}})
	}

	covered := map[int]bool{}
	marks := map[int]bool{}
	for _, d := range s.DiagLines {
		marks[d] = true
	}
	if b.opt.Mode != config.ModeSkeleton {
		var loose []int
		for _, d := range s.DiagLines {
			si := symbolAt(an.Symbols, d)
			if si < 0 || an.Symbols[si].EndLine-an.Symbols[si].StartLine+1 > b.opt.MaxBodyLines {
				loose = append(loose, d)
				continue
			}
			if covered[si] {
				continue
			}
			covered[si] = true
			sym := an.Symbols[si]
			cat := CatSource
			if sym.Kind == language.KindTest {
				cat = CatTests
			}
			title := fmt.Sprintf("%s (lines %d–%d, error at line %d)", sym.FullName(), sym.StartLine, sym.EndLine, d)
			vs := []Variant{b.variant(cat, "full", title, numbered(lines, sym.StartLine, sym.EndLine, marks))}
			vs = append(vs, b.windowVariants(lines, d, marks, rel)...)
			vs = append(vs, b.variant(sigCat(sym), "signature", sym.FullName(), sigText(sym)))
			b.add(Section{ID: fmt.Sprintf("%s#diag%d", rel, d), File: rel, Title: sym.FullName(), Line: sym.StartLine,
				FileRank: rank, Priority: prio(9, s.Score), Variants: vs})
		}
		for _, cluster := range b.cluster(loose) {
			vs := b.windowVariants(lines, cluster[0], marks, rel)
			b.add(Section{ID: fmt.Sprintf("%s#win%d", rel, cluster[0]), File: rel, Title: fmt.Sprintf("around line %d", cluster[0]),
				Line: cluster[0], FileRank: rank, Priority: prio(9, s.Score), Variants: vs})
		}
	}

	shown := 0
	for i, sym := range an.Symbols {
		if covered[i] {
			continue
		}
		focus, isFocus := s.HasFocus(i)
		if !isFocus && shown >= maxSymbolsPerFile {
			continue
		}
		prioBase := 3
		switch {
		case isFocus && focus.Level >= 2 && isFuncLike(sym):
			prioBase = 8
		case isFocus && !isFuncLike(sym) && focus.Level >= 2:
			prioBase = 7
		case isFocus:
			prioBase = 6
		case sym.Kind == language.KindTest:
			prioBase = 2
		}
		var vs []Variant
		size := sym.EndLine - sym.StartLine + 1
		if b.opt.Mode == config.ModeBalanced && isFocus && isFuncLike(sym) && size <= b.opt.MaxBodyLines {
			title := fmt.Sprintf("%s (lines %d–%d)", sym.FullName(), sym.StartLine, sym.EndLine)
			vs = append(vs, b.variant(bodyCat(sym), "full", title, numbered(lines, sym.StartLine, sym.EndLine, marks)))
		}
		vs = append(vs, b.variant(sigCat(sym), "signature", sym.FullName(), sigText(sym)))
		if !isFocus {
			shown++
		}
		b.add(Section{ID: fmt.Sprintf("%s#sym%d", rel, i), File: rel, Title: sym.FullName(), Line: sym.StartLine,
			FileRank: rank, Priority: base(prioBase), Variants: vs})
	}
	if shown >= maxSymbolsPerFile {
		b.warns = append(b.warns, fmt.Sprintf("%s: only the first %d non-focus declarations are listed", rel, maxSymbolsPerFile))
	}
	_ = e
}

func (b *builder) addFullFile(rank int, s *ranking.Scored, lines []string) {
	an, rel := s.Entry.Analysis, s.Entry.File.Path
	marks := map[int]bool{}
	for _, d := range s.DiagLines {
		marks[d] = true
	}
	var sigs []string
	for _, sym := range an.Symbols {
		sigs = append(sigs, sigText(sym))
	}
	vs := []Variant{b.variant(CatSource, "full", fmt.Sprintf("%s (complete file, %d lines)", rel, len(lines)), numbered(lines, 1, len(lines), marks))}
	if hdr := headerText(an); hdr != "" {
		sigs = append([]string{hdr}, sigs...)
	}
	vs = append(vs, b.variant(CatSymbols, "signature", rel, joinDecls(sigs)))
	b.add(Section{ID: rel + "#file", File: rel, Title: rel, FileRank: rank, Priority: prio(8, s.Score), Variants: vs})
}

func isFuncLike(sym language.Symbol) bool {
	return sym.Kind == language.KindFunc || sym.Kind == language.KindMethod || sym.Kind == language.KindTest
}

func sigCat(sym language.Symbol) Category {
	if sym.Kind == language.KindTest {
		return CatTests
	}
	return CatSymbols
}

func bodyCat(sym language.Symbol) Category {
	if sym.Kind == language.KindTest {
		return CatTests
	}
	return CatSource
}

func symbolAt(syms []language.Symbol, line int) int {
	best := -1
	for i, s := range syms {
		if line >= s.StartLine && line <= s.EndLine {
			if best < 0 || s.EndLine-s.StartLine < syms[best].EndLine-syms[best].StartLine {
				best = i
			}
		}
	}
	return best
}

func headerText(an *language.FileAnalysis) string {
	if an.Package == "" && len(an.Imports) == 0 {
		return ""
	}
	var sb strings.Builder
	if an.Package != "" {
		sb.WriteString("package " + an.Package)
	}
	if len(an.Imports) > 0 {
		var paths []string
		for _, imp := range an.Imports {
			paths = append(paths, imp.Path)
		}
		sort.Strings(paths)
		if len(paths) > maxImportsShown {
			paths = append(paths[:maxImportsShown], fmt.Sprintf("… (+%d more)", len(an.Imports)-maxImportsShown))
		}
		sb.WriteString("\n// imports: " + strings.Join(paths, ", "))
	}
	return sb.String()
}

// sigText renders a declaration without its body, with the first line of its
// doc comment and its line range.
func sigText(sym language.Symbol) string {
	sig := sym.Signature
	loc := fmt.Sprintf("// L%d-%d", sym.StartLine, sym.EndLine)
	if sym.StartLine == sym.EndLine {
		loc = fmt.Sprintf("// L%d", sym.StartLine)
	}
	if i := strings.IndexByte(sig, '\n'); i >= 0 {
		sig = sig[:i] + "  " + loc + sig[i:]
	} else {
		sig += "  " + loc
	}
	if doc := firstLine(sym.Doc); doc != "" {
		sig = "// " + doc + "\n" + sig
	}
	return sig
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 140 {
		s = string([]rune(s)[:137]) + "..."
	}
	return s
}

func joinDecls(decls []string) string {
	var sb strings.Builder
	for i, d := range decls {
		if i > 0 {
			if strings.Contains(d, "\n") || strings.Contains(decls[i-1], "\n") {
				sb.WriteString("\n\n")
			} else {
				sb.WriteString("\n")
			}
		}
		sb.WriteString(d)
	}
	return sb.String()
}

// ---------- windows ----------

// numbered renders lines [from,to] with line numbers; marked lines get a '>'.
func numbered(lines []string, from, to int, marks map[int]bool) string {
	if from < 1 {
		from = 1
	}
	if to > len(lines) {
		to = len(lines)
	}
	width := len(strconv.Itoa(to))
	var sb strings.Builder
	for i := from; i <= to; i++ {
		prefix := "  "
		if marks[i] {
			prefix = "> "
		}
		sb.WriteString(prefix)
		sb.WriteString(fmt.Sprintf("%*d | ", width, i))
		sb.WriteString(strings.TrimRight(lines[i-1], " \t\r"))
		sb.WriteByte('\n')
	}
	return strings.TrimRight(sb.String(), "\n")
}

func (b *builder) windowVariants(lines []string, center int, marks map[int]bool, rel string) []Variant {
	var vs []Variant
	radii := []int{b.opt.ContextLines}
	if b.opt.ContextLines > 3 {
		radii = append(radii, 3)
	}
	for _, r := range radii {
		from, to := center-r, center+r
		if from < 1 {
			from = 1
		}
		if to > len(lines) {
			to = len(lines)
		}
		title := fmt.Sprintf("Lines %d–%d of %d (excerpt around line %d)", from, to, len(lines), center)
		vs = append(vs, b.variant(CatSource, "excerpt", title, numbered(lines, from, to, marks)))
	}
	return vs
}

// cluster groups sorted line numbers closer than one context window apart.
func (b *builder) cluster(ls []int) [][]int {
	sort.Ints(ls)
	var out [][]int
	for _, l := range ls {
		if n := len(out); n > 0 && l-out[n-1][len(out[n-1])-1] <= 2*b.opt.ContextLines+1 {
			out[n-1] = append(out[n-1], l)
		} else {
			out = append(out, []int{l})
		}
	}
	return out
}

// ---------- non-structural files ----------

func (b *builder) addText(rank int, s *ranking.Scored, lines []string) {
	rel := s.Entry.File.Path
	marks := map[int]bool{}
	for _, d := range s.DiagLines {
		marks[d] = true
	}
	if b.opt.Mode == config.ModeFull {
		vs := []Variant{b.variant(CatSource, "full", fmt.Sprintf("%s (complete file, %d lines, text-based)", rel, len(lines)), numbered(lines, 1, len(lines), marks))}
		vs = append(vs, b.variant(CatSource, "excerpt", fmt.Sprintf("Lines 1–%d of %d (excerpt, text-based)", min(40, len(lines)), len(lines)), numbered(lines, 1, min(40, len(lines)), marks)))
		b.add(Section{ID: rel + "#file", File: rel, Title: rel, FileRank: rank, Priority: prio(8, s.Score), Variants: vs})
		return
	}
	hits := b.hitLines(lines)
	for d := range marks {
		hits = append(hits, d)
	}
	hits = uniqueInts(hits)
	if len(hits) == 0 && s.Explicit {
		n := min(40, len(lines))
		hits = nil
		b.add(Section{ID: rel + "#head", File: rel, Title: "beginning of file", Line: 1, FileRank: rank, Priority: prio(6, s.Score),
			Variants: []Variant{b.variant(CatSource, "excerpt", fmt.Sprintf("Lines 1–%d of %d (excerpt, text-based)", n, len(lines)), numbered(lines, 1, n, marks))}})
		return
	}
	if len(hits) == 0 {
		return
	}
	matchText := matchLines(lines, hits, 12)
	matchVar := b.variant(CatSource, "matches", fmt.Sprintf("Matching lines in %s (text-based; no structural analysis)", rel), matchText)
	if b.opt.Mode == config.ModeSkeleton {
		b.add(Section{ID: rel + "#matches", File: rel, Title: "matching lines", Line: hits[0], FileRank: rank, Priority: prio(5, s.Score), Variants: []Variant{matchVar}})
		return
	}
	radius := b.opt.ContextLines
	if len(s.DiagLines) == 0 {
		radius = max(2, b.opt.ContextLines/2)
	}
	n := 0
	for _, c := range clusterInts(hits, 2*radius+1) {
		if n >= 3 {
			break
		}
		n++
		from, to := max(1, c[0]-radius), min(len(lines), c[len(c)-1]+radius)
		title := fmt.Sprintf("Lines %d–%d of %d (excerpt, text-based)", from, to, len(lines))
		pr := prio(6, s.Score)
		if len(s.DiagLines) > 0 && containsAny(c, s.DiagLines) {
			pr = prio(9, s.Score)
		}
		vs := []Variant{b.variant(CatSource, "excerpt", title, numbered(lines, from, to, marks))}
		vs = append(vs, b.variant(CatSource, "matches", title, matchLines(lines, c, 6)))
		b.add(Section{ID: fmt.Sprintf("%s#win%d", rel, c[0]), File: rel, Title: fmt.Sprintf("lines %d–%d", from, to), Line: from, FileRank: rank, Priority: pr, Variants: vs})
	}
}

func matchLines(lines []string, hits []int, limit int) string {
	var sb strings.Builder
	for i, h := range hits {
		if i >= limit {
			fmt.Fprintf(&sb, "... (%d more matching lines)\n", len(hits)-limit)
			break
		}
		t := strings.TrimSpace(lines[h-1])
		if len([]rune(t)) > 160 {
			t = string([]rune(t)[:157]) + "..."
		}
		fmt.Fprintf(&sb, "L%d: %s\n", h, t)
	}
	return strings.TrimRight(sb.String(), "\n")
}

// hitLines returns the lines that best match the task terms (text search).
func (b *builder) hitLines(lines []string) []int {
	t := b.in.Task
	var strong, weak []string
	for _, id := range t.Identifiers {
		strong = append(strong, strings.ToLower(id))
	}
	for _, k := range t.Keywords {
		if len(k) < 4 || ranking.IsStopword(k) {
			continue
		}
		switch r := ranking.TermRarity(b.in.Index, k); {
		case r >= 2:
			strong = append(strong, k)
		case r == 1:
			weak = append(weak, k)
		}
	}
	terms := strong
	if len(terms) == 0 {
		terms = weak
	}
	if len(terms) == 0 {
		return nil
	}
	type scored struct{ line, n int }
	var ss []scored
	for i, l := range lines {
		low := strings.ToLower(l)
		n := 0
		for _, term := range terms {
			if strings.Contains(low, term) {
				n++
			}
		}
		if n > 0 {
			ss = append(ss, scored{i + 1, n})
		}
	}
	sort.SliceStable(ss, func(i, j int) bool { return ss[i].n > ss[j].n })
	if len(ss) > 12 {
		ss = ss[:12]
	}
	out := make([]int, len(ss))
	for i, s := range ss {
		out[i] = s.line
	}
	sort.Ints(out)
	return out
}

func uniqueInts(in []int) []int {
	sort.Ints(in)
	var out []int
	for i, v := range in {
		if i == 0 || v != in[i-1] {
			out = append(out, v)
		}
	}
	return out
}

func clusterInts(ls []int, gap int) [][]int {
	var out [][]int
	for _, l := range ls {
		if n := len(out); n > 0 && l-out[n-1][len(out[n-1])-1] <= gap {
			out[n-1] = append(out[n-1], l)
		} else {
			out = append(out, []int{l})
		}
	}
	return out
}

func containsAny(set []int, want []int) bool {
	for _, a := range set {
		for _, w := range want {
			if a == w {
				return true
			}
		}
	}
	return false
}

// ---------- routes and related ----------

func (b *builder) addRoutes() {
	var lines []string
	top := 0
	for _, s := range b.in.Selected {
		if top == 0 {
			top = s.Score
		}
		for _, r := range s.Entry.Analysis.Routes {
			kind := "direct"
			if r.Heuristic {
				kind = "heuristic"
			}
			handler := r.Handler
			if handler == "" {
				handler = "?"
			}
			lines = append(lines, fmt.Sprintf("- `%s %s` → `%s` — %s:%d (%s, %s)", r.Method, r.Path, handler, s.Entry.File.Path, r.Line, r.Framework, kind))
		}
	}
	if len(lines) == 0 {
		return
	}
	full := lines
	if len(full) > maxRoutes {
		full = append(full[:maxRoutes:maxRoutes], fmt.Sprintf("- … (%d more routes)", len(lines)-maxRoutes))
	}
	vs := []Variant{b.variant(CatRoutes, "routes", "Routes", strings.Join(full, "\n"))}
	if len(lines) > 8 {
		short := append(lines[:8:8], fmt.Sprintf("- … (%d more routes)", len(lines)-8))
		vs = append(vs, b.variant(CatRoutes, "routes", "Routes", strings.Join(short, "\n")))
	}
	b.add(Section{ID: "routes", File: "", Title: "routes", FileRank: -1, Priority: prio(7, top), Variants: vs})
}

func (b *builder) addRelated(rank int, r graph.Related) {
	e := r.Entry
	lines := b.fileLines(e)
	if lines == nil {
		return
	}
	sym := e.Analysis.Symbols[r.Sym]
	rel := e.File.Path
	var vs []Variant
	size := sym.EndLine - sym.StartLine + 1
	id := fmt.Sprintf("%s#rel%d", rel, r.Sym)
	if r.Test {
		if b.opt.Mode != config.ModeSkeleton && size <= testBodyLines {
			vs = append(vs, b.variant(CatTests, "full", fmt.Sprintf("%s (lines %d–%d)", sym.FullName(), sym.StartLine, sym.EndLine), numbered(lines, sym.StartLine, sym.EndLine, nil)))
		}
		vs = append(vs, b.variant(CatTests, "signature", sym.FullName(), sigText(sym)))
		b.add(Section{ID: id, File: rel, Title: sym.FullName(), Line: sym.StartLine, FileRank: rank, Priority: prio(4, 500), Variants: vs})
		return
	}
	if b.opt.Mode != config.ModeSkeleton && isFuncLike(sym) && size <= relatedBodyLines {
		vs = append(vs, b.variant(CatSource, "full", fmt.Sprintf("%s (lines %d–%d)", sym.FullName(), sym.StartLine, sym.EndLine), numbered(lines, sym.StartLine, sym.EndLine, nil)))
	}
	vs = append(vs, b.variant(CatSymbols, "signature", sym.FullName(), sigText(sym)))
	b.add(Section{ID: id, File: rel, Title: sym.FullName(), Line: sym.StartLine, FileRank: rank, Priority: prio(5-(r.Depth-1), 500), Variants: vs})
}
