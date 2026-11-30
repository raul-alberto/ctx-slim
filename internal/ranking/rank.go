package ranking

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/language"
)

// Scoring weights. Explicit evidence (paths, diagnostics, exact symbols)
// dominates fuzzy keyword evidence by design.
const (
	ptsExplicitPath   = 100
	ptsAmbiguousPath  = 60
	ptsDiagnostic     = 40
	ptsSymbolExact    = 50
	ptsSymbolFold     = 35
	capSymbolExact    = 120
	ptsIdentMention   = 10
	capIdentMention   = 30
	ptsFileNameTerm   = 12
	ptsFileNameExact  = 25
	capFileName       = 36
	ptsDirTerm        = 5
	capDir            = 15
	ptsSymbolNameTerm = 8
	capSymbolNameTerm = 32
	ptsDocTerm        = 3
	capDocTerm        = 9
	capContent        = 40
	ptsRoute          = 18
	ptsRouteHandler   = 25

	// MinScore is the minimum score for a file to be selected.
	MinScore = 20
)

// Reason explains one scoring contribution.
type Reason struct {
	Points int
	Text   string
}

// Focus marks a symbol of a selected file as directly relevant.
type Focus struct {
	Sym   int    // index into Entry.Analysis.Symbols
	Level int    // 4 diagnostic location, 3 exact name, 2 case-insensitive name, 1 name keyword
	Why   string // human readable
}

// Scored is a ranked file.
type Scored struct {
	Entry     *index.Entry
	Score     int
	Reasons   []Reason
	Explicit  bool
	DiagLines []int
	Focus     []Focus
}

// ReasonTexts returns the reasons ordered by weight (stable).
func (s *Scored) ReasonTexts() []string {
	rs := append([]Reason(nil), s.Reasons...)
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Points > rs[j].Points })
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Text
	}
	return out
}

// HasFocus reports whether symbol i is a focus symbol.
func (s *Scored) HasFocus(i int) (Focus, bool) {
	for _, f := range s.Focus {
		if f.Sym == i {
			return f, true
		}
	}
	return Focus{}, false
}

type ranker struct {
	ix        *index.Index
	task      *Task
	n         int
	qterms    map[string]bool
	idents    []identInfo
	diag      map[string][]int
	explicit  map[string]bool
	routeHits map[string][]Reason
}

type identInfo struct {
	raw   string
	whole string
}

func (r *ranker) rarity(term string) int {
	df := r.ix.DF[term]
	common := r.n / 3
	if common < 6 { // in small repositories relative frequency is meaningless
		common = 6
	}
	switch {
	case df <= 1:
		return 3
	case df <= 2 || df*10 <= r.n:
		return 2
	case df <= common:
		return 1
	}
	return 0
}

// Rank scores every indexed file. The result is sorted by score (descending)
// then path, so it is fully deterministic.
func Rank(ix *index.Index, t *Task) []*Scored {
	r := &ranker{ix: ix, task: t, n: len(ix.Entries), qterms: map[string]bool{},
		diag: map[string][]int{}, explicit: map[string]bool{}, routeHits: map[string][]Reason{}}
	for _, k := range t.Keywords {
		r.qterms[k] = true
	}
	for _, id := range t.Identifiers {
		r.idents = append(r.idents, identInfo{raw: id, whole: WholeTerm(id)})
		for _, term := range index.Terms(id) {
			if !IsStopword(term) {
				r.qterms[term] = true
			}
		}
	}
	for _, p := range t.Paths {
		r.explicit[p] = true
	}
	for _, d := range t.Diagnostics {
		r.diag[d.Path] = append(r.diag[d.Path], d.Line)
	}
	r.computeRouteHits()
	out := make([]*Scored, 0, len(ix.Entries))
	for _, e := range ix.Entries {
		s := r.score(e)
		if s.Score > 0 {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Entry.File.Path < out[j].Entry.File.Path
	})
	return out
}

// Select returns the files to include (at most top, each scoring at least
// MinScore) and a list of near misses that were not selected.
func Select(ranked []*Scored, top int) (selected, nearMiss []*Scored) {
	for _, s := range ranked {
		if s.Score >= MinScore && len(selected) < top {
			selected = append(selected, s)
		} else if len(nearMiss) < 10 {
			nearMiss = append(nearMiss, s)
		}
	}
	return selected, nearMiss
}

// Confidence summarises how trustworthy a selection is.
func Confidence(selected []*Scored) string {
	if len(selected) == 0 {
		return "none"
	}
	switch top := selected[0].Score; {
	case top >= 80:
		return "high"
	case top >= 45:
		return "medium"
	}
	return "low"
}

func (r *ranker) computeRouteHits() {
	type handler struct{ name, desc string }
	var handlers []handler
	for _, e := range r.ix.Entries {
		for _, rt := range e.Analysis.Routes {
			var matched []string
			for _, seg := range strings.FieldsFunc(rt.Path, func(c rune) bool {
				return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_')
			}) {
				for _, term := range index.Terms(seg) {
					if r.qterms[term] && r.rarity(term) >= 1 && !IsStopword(term) {
						matched = append(matched, term)
					}
				}
			}
			if len(matched) == 0 {
				continue
			}
			desc := fmt.Sprintf("%s %s", rt.Method, rt.Path)
			r.routeHits[e.File.Path] = append(r.routeHits[e.File.Path],
				Reason{ptsRoute, fmt.Sprintf("Registers route %s matching task term %q.", desc, matched[0])})
			h := rt.Handler
			if i := strings.LastIndexByte(h, '.'); i >= 0 {
				h = h[i+1:]
			}
			if h != "" && h != "func literal" && !strings.ContainsAny(h, "(){}[]*& ") {
				handlers = append(handlers, handler{h, desc})
			}
		}
	}
	for _, h := range handlers {
		for _, e := range r.ix.Entries {
			for _, sym := range e.Analysis.Symbols {
				if sym.Name == h.name && (sym.Kind == language.KindFunc || sym.Kind == language.KindMethod) {
					r.routeHits[e.File.Path] = append(r.routeHits[e.File.Path],
						Reason{ptsRouteHandler, fmt.Sprintf("Declares `%s`, the name of a handler registered for route %s (matched by name).", h.name, h.desc)})
				}
			}
		}
	}
}

func (r *ranker) score(e *index.Entry) *Scored {
	s := &Scored{Entry: e}
	rel := e.File.Path
	add := func(p int, text string) {
		s.Score += p
		s.Reasons = append(s.Reasons, Reason{p, text})
	}

	if r.explicit[rel] {
		s.Explicit = true
		if r.task.Ambiguous[rel] {
			add(ptsAmbiguousPath, "File name referenced in the task (ambiguous: several files share this name).")
		} else {
			add(ptsExplicitPath, "Explicitly referenced in the task.")
		}
	}
	if lines, ok := r.diag[rel]; ok {
		s.DiagLines = lines
		ls := make([]string, len(lines))
		for i, l := range lines {
			ls[i] = fmt.Sprint(l)
		}
		add(ptsDiagnostic, "Diagnostic points to line "+strings.Join(ls, ", ")+".")
	}
	for _, rr := range r.routeHits[rel] {
		add(rr.Points, rr.Text)
	}

	r.scoreSymbols(e, s, add)
	r.scoreIdentMentions(e, s, add)
	r.scorePathTerms(e, add)
	r.scoreContent(e, add)

	if (e.File.Kind == language.FileDoc || e.File.Kind == language.FileUnknown) && !s.Explicit {
		s.Score /= 2
	}
	return s
}

func (r *ranker) scoreSymbols(e *index.Entry, s *Scored, add func(int, string)) {
	exactPts, namePts, docPts, weakFocus := 0, 0, 0, 0
	for i, sym := range e.Analysis.Symbols {
		names := append([]string{sym.Name}, sym.Names...)
		for _, d := range s.DiagLines {
			if d >= sym.StartLine && d <= sym.EndLine {
				s.Focus = append(s.Focus, Focus{i, 4, fmt.Sprintf("contains diagnostic line %d", d)})
				break
			}
		}
		matchedExact := false
		for _, id := range r.idents {
			for _, n := range names {
				switch {
				case id.raw == n:
					if exactPts < capSymbolExact {
						exactPts += ptsSymbolExact
						add(ptsSymbolExact, fmt.Sprintf("Declares %s `%s` named in the task.", kindWord(sym), sym.FullName()))
					}
					s.addFocus(i, 3, fmt.Sprintf("name `%s` appears in the task", n))
					matchedExact = true
				case strings.EqualFold(id.raw, n) && exactPts < capSymbolExact:
					exactPts += ptsSymbolFold
					add(ptsSymbolFold, fmt.Sprintf("Declares %s `%s` (case-insensitive match with the task).", kindWord(sym), sym.FullName()))
					s.addFocus(i, 2, fmt.Sprintf("name `%s` matches `%s`", n, id.raw))
					matchedExact = true
				}
			}
		}
		if matchedExact {
			continue
		}
		var hit []string
		strong := false
		for _, term := range index.Terms(sym.Name) {
			if r.qterms[term] && !IsStopword(term) {
				if rar := r.rarity(term); rar >= 1 {
					hit = append(hit, term)
					if rar >= 2 {
						strong = true
					}
				}
			}
		}
		hit = unique(hit)
		if len(hit) > 0 && namePts < capSymbolNameTerm {
			p := ptsSymbolNameTerm
			if len(hit) > 1 {
				p *= 2
			}
			namePts += p
			add(p, fmt.Sprintf("Symbol `%s` name matches task term(s): %s.", sym.FullName(), strings.Join(hit, ", ")))
			if weakFocus < 5 || len(hit) > 1 || strong {
				weakFocus++
				s.addFocus(i, 1, "name matches task term "+hit[0])
			}
		}
		if sym.Doc != "" && docPts < capDocTerm {
			for _, w := range index.Words(sym.Doc) {
				for _, term := range index.Terms(w) {
					if r.qterms[term] && r.rarity(term) >= 2 && !IsStopword(term) && docPts < capDocTerm {
						docPts += ptsDocTerm
						add(ptsDocTerm, fmt.Sprintf("Documentation of `%s` mentions %q.", sym.FullName(), term))
					}
				}
			}
		}
	}
}

// WholeTermOrSelf is WholeTerm with a fallback to the lower-cased input.
func WholeTermOrSelf(n string) string {
	if w := WholeTerm(n); w != "" {
		return w
	}
	return strings.ToLower(n)
}

func (s *Scored) addFocus(sym, level int, why string) {
	for i, f := range s.Focus {
		if f.Sym == sym {
			if level > f.Level {
				s.Focus[i].Level, s.Focus[i].Why = level, why
			}
			return
		}
	}
	s.Focus = append(s.Focus, Focus{sym, level, why})
}

func kindWord(sym language.Symbol) string {
	switch sym.Kind {
	case language.KindMethod:
		return "method"
	case language.KindStruct:
		return "struct"
	case language.KindInterface:
		return "interface"
	case language.KindTest:
		return "test"
	case language.KindFunc:
		return "function"
	}
	return string(sym.Kind)
}

func (r *ranker) scoreIdentMentions(e *index.Entry, s *Scored, add func(int, string)) {
	pts := 0
	declared := map[string]bool{}
	for _, sym := range e.Analysis.Symbols {
		declared[sym.Name] = true
		for _, n := range sym.Names {
			declared[n] = true
		}
	}
	for _, id := range r.idents {
		if pts >= capIdentMention || id.whole == "" || declared[id.raw] {
			continue
		}
		if e.Terms[id.whole] > 0 {
			pts += ptsIdentMention
			add(ptsIdentMention, fmt.Sprintf("Mentions identifier `%s`.", id.raw))
		}
	}
}

func (r *ranker) scorePathTerms(e *index.Entry, add func(int, string)) {
	rel := e.File.Path
	base := path.Base(rel)
	stem := strings.TrimSuffix(base, path.Ext(base))
	fileTerms := map[string]bool{}
	for _, t := range index.Terms(stem) {
		fileTerms[t] = true
	}
	nameHits := 0
	var hits []string
	for term := range fileTerms {
		if !r.qterms[term] || IsStopword(term) {
			continue
		}
		if r.rarity(term) >= 1 || r.isIdentWhole(term) {
			hits = append(hits, term)
		}
	}
	sort.Strings(hits)
	for _, h := range hits {
		if nameHits >= capFileName {
			break
		}
		p := ptsFileNameTerm
		if r.isIdentWhole(h) {
			p = ptsFileNameExact
		}
		nameHits += p
		add(p, fmt.Sprintf("File name matches %q.", h))
	}
	dirPts := 0
	segs := strings.Split(rel, "/")
	var dirHits []string
	for _, d := range segs[:len(segs)-1] {
		for _, term := range index.Terms(d) {
			if r.qterms[term] && !IsStopword(term) && r.rarity(term) >= 1 {
				dirHits = append(dirHits, term)
			}
		}
	}
	for _, h := range unique(dirHits) {
		if dirPts >= capDir {
			break
		}
		dirPts += ptsDirTerm
		add(ptsDirTerm, fmt.Sprintf("Directory name matches %q.", h))
	}
}

func (r *ranker) isIdentWhole(term string) bool {
	for _, id := range r.idents {
		if id.whole == term {
			return true
		}
	}
	return false
}

func (r *ranker) scoreContent(e *index.Entry, add func(int, string)) {
	type hit struct {
		term string
		pts  int
	}
	var hits []hit
	total := 0
	terms := make([]string, 0, len(r.qterms))
	for t := range r.qterms {
		terms = append(terms, t)
	}
	sort.Strings(terms)
	for _, term := range terms {
		tf := e.Terms[term]
		if tf == 0 || IsStopword(term) {
			continue
		}
		rar := r.rarity(term)
		if rar == 0 {
			continue
		}
		p := 2 + 2*rar
		if tf >= 3 {
			p += 2
		}
		hits = append(hits, hit{term, p})
		total += p
	}
	if len(hits) == 0 {
		return
	}
	if total > capContent {
		total = capContent
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].pts > hits[j].pts })
	names := make([]string, 0, 5)
	for i := 0; i < len(hits) && i < 5; i++ {
		names = append(names, hits[i].term)
	}
	add(total, "Content matches task keywords: "+strings.Join(names, ", ")+".")
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// TermRarity exposes the rarity bucket (0 common … 3 rare) of a normalised
// term for other packages (for example line matching during extraction).
func TermRarity(ix *index.Index, term string) int {
	r := &ranker{ix: ix, n: len(ix.Entries)}
	return r.rarity(term)
}
