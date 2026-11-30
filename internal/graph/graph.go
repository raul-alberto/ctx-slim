// Package graph builds the local Go package dependency graph from go.mod and
// import declarations, and expands a selection to closely related symbols
// with bounded traversal.
package graph

import (
	"bufio"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/discovery"
	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/language"
	"github.com/raul-alberto/ctx-slim/internal/ranking"
)

// Pkg is one Go package directory.
type Pkg struct {
	Dir        string
	Name       string
	Files      []*index.Entry
	Imports    map[string]bool // local package dirs imported
	External   map[string]bool // external/stdlib import paths
	ImportedBy map[string]bool // local package dirs importing this one
}

// Graph is the local package graph.
type Graph struct {
	Module string
	Pkgs   map[string]*Pkg
}

// ReadModulePath returns the module path declared in the root go.mod, or "".
func ReadModulePath(ix *index.Index) string {
	data, err := discovery.ReadFile(ix.Root, "go.mod", 1<<20)
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "module ") || strings.HasPrefix(line, "module\t") {
			return strings.Trim(strings.TrimSpace(line[len("module"):]), `"`)
		}
	}
	return ""
}

// Build creates the graph for all Go files in the index.
func Build(ix *index.Index, module string) *Graph {
	g := &Graph{Module: module, Pkgs: map[string]*Pkg{}}
	for _, e := range ix.Entries {
		if e.Analysis.Language != "Go" || !e.Analysis.Structural {
			continue
		}
		dir := path.Dir(e.File.Path)
		p := g.Pkgs[dir]
		if p == nil {
			p = &Pkg{Dir: dir, Imports: map[string]bool{}, External: map[string]bool{}, ImportedBy: map[string]bool{}}
			g.Pkgs[dir] = p
		}
		p.Files = append(p.Files, e)
		if !e.Analysis.IsTest && e.Analysis.Package != "" {
			p.Name = e.Analysis.Package
		}
	}
	for dir, p := range g.Pkgs {
		for _, e := range p.Files {
			for _, imp := range e.Analysis.Imports {
				if d, ok := g.ResolveImport(imp.Path); ok {
					if d != dir {
						p.Imports[d] = true
						g.Pkgs[d].ImportedBy[dir] = true
					}
				} else {
					p.External[imp.Path] = true
				}
			}
		}
	}
	return g
}

// ResolveImport maps an import path to a local package directory.
func (g *Graph) ResolveImport(importPath string) (string, bool) {
	if g.Module == "" {
		return "", false
	}
	var dir string
	switch {
	case importPath == g.Module:
		dir = "."
	case strings.HasPrefix(importPath, g.Module+"/"):
		dir = strings.TrimPrefix(importPath, g.Module+"/")
	default:
		return "", false
	}
	_, ok := g.Pkgs[dir]
	return dir, ok
}

// Related is a symbol outside the selected files that a selected symbol uses
// (or a test that exercises one).
type Related struct {
	Entry *index.Entry
	Sym   int
	Via   string
	Depth int
	Test  bool
}

type symKey struct {
	path string
	idx  int
}

const maxFrontierWithoutFocus = 12

// Expand finds symbols related to the focus symbols of the selected files by
// following identifier and qualified references up to depth levels, and adds
// tests of the same package that exercise those symbols. At most maxRelated
// non-test results are returned.
func (g *Graph) Expand(selected []*ranking.Scored, depth, maxRelated int) []Related {
	selectedPaths := map[string]bool{}
	for _, s := range selected {
		selectedPaths[s.Entry.File.Path] = true
	}
	declared := map[string]map[string][]symKey{}
	dirs := make([]string, 0, len(g.Pkgs))
	for d := range g.Pkgs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	entryOf := map[string]*index.Entry{}
	for _, d := range dirs {
		m := map[string][]symKey{}
		for _, e := range g.Pkgs[d].Files {
			entryOf[e.File.Path] = e
			if e.Analysis.IsTest {
				continue
			}
			for i, sym := range e.Analysis.Symbols {
				if sym.Kind == language.KindMethod || sym.Name == "main" || sym.Name == "init" {
					continue
				}
				names := sym.Names
				if len(names) == 0 {
					names = []string{sym.Name}
				}
				for _, n := range names {
					m[n] = append(m[n], symKey{e.File.Path, i})
				}
			}
		}
		declared[d] = m
	}

	type item struct {
		e   *index.Entry
		sym int
	}
	var frontier []item
	for _, s := range selected {
		e := s.Entry
		if e.Analysis.Language != "Go" || !e.Analysis.Structural {
			continue
		}
		if len(s.Focus) > 0 {
			for _, f := range s.Focus {
				frontier = append(frontier, item{e, f.Sym})
			}
		} else if s.Explicit {
			for i := range e.Analysis.Symbols {
				if i >= maxFrontierWithoutFocus {
					break
				}
				frontier = append(frontier, item{e, i})
			}
		}
	}

	var out []Related
	seen := map[symKey]bool{}
	for d := 1; d <= depth && len(frontier) > 0; d++ {
		var next []item
		for _, it := range frontier {
			sym := it.e.Analysis.Symbols[it.sym]
			dir := path.Dir(it.e.File.Path)
			consider := func(k symKey, via string) {
				if selectedPaths[k.path] || seen[k] || len(out) >= maxRelated {
					return
				}
				seen[k] = true
				e := entryOf[k.path]
				out = append(out, Related{Entry: e, Sym: k.idx, Via: via, Depth: d})
				next = append(next, item{e, k.idx})
			}
			via := fmt.Sprintf("used by `%s`", sym.FullName())
			for _, id := range sym.Idents {
				for _, k := range declared[dir][id] {
					consider(k, via)
				}
			}
			for _, u := range sym.Uses {
				if pd, ok := g.ResolveImport(u.Pkg); ok {
					for _, k := range declared[pd][u.Name] {
						consider(k, fmt.Sprintf("used by `%s` as %s", sym.FullName(), u.Name))
					}
				}
			}
		}
		frontier = next
	}

	// Related tests: tests in the same package that name or call a focus symbol.
	const maxTests = 8
	nTests := 0
	seenTest := map[symKey]bool{}
	for _, s := range selected {
		e := s.Entry
		if e.Analysis.Language != "Go" || e.Analysis.IsTest || len(s.Focus) == 0 {
			continue
		}
		pkg := g.Pkgs[path.Dir(e.File.Path)]
		if pkg == nil {
			continue
		}
		for _, f := range s.Focus {
			fs := e.Analysis.Symbols[f.Sym]
			for _, te := range pkg.Files {
				if !te.Analysis.IsTest || selectedPaths[te.File.Path] {
					continue
				}
				for ti, ts := range te.Analysis.Symbols {
					k := symKey{te.File.Path, ti}
					if ts.Kind != language.KindTest || seenTest[k] || nTests >= maxTests {
						continue
					}
					if testMentions(ts, fs) {
						seenTest[k] = true
						nTests++
						out = append(out, Related{Entry: te, Sym: ti, Test: true, Depth: 1,
							Via: fmt.Sprintf("a test of `%s`", fs.FullName())})
					}
				}
			}
		}
	}
	return out
}

func testMentions(test, target language.Symbol) bool {
	if strings.Contains(strings.ToLower(test.Name), strings.ToLower(target.Name)) && len(target.Name) >= 4 {
		return true
	}
	for _, id := range test.Idents {
		if id == target.Name {
			return true
		}
	}
	return false
}

// Describe returns one line per package in dirs describing local relationships.
func (g *Graph) Describe(dirs []string) []string {
	sort.Strings(dirs)
	var lines []string
	for _, d := range dirs {
		p := g.Pkgs[d]
		if p == nil {
			continue
		}
		name := d
		if p.Name != "" {
			name = fmt.Sprintf("%s (package %s)", d, p.Name)
		}
		var parts []string
		if v := sortedKeys(p.Imports); len(v) > 0 {
			parts = append(parts, "imports "+strings.Join(v, ", "))
		}
		if v := sortedKeys(p.ImportedBy); len(v) > 0 {
			parts = append(parts, "imported by "+strings.Join(limit(v, 6), ", "))
		}
		if v := sortedKeys(p.External); len(v) > 0 {
			parts = append(parts, "external: "+strings.Join(limit(v, 8), ", "))
		}
		if len(parts) == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("`%s` — %s", name, strings.Join(parts, "; ")))
	}
	return lines
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func limit(in []string, n int) []string {
	if len(in) <= n {
		return in
	}
	return append(append([]string(nil), in[:n]...), fmt.Sprintf("… (+%d more)", len(in)-n))
}
