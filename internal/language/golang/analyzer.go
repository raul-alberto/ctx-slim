// Package golang implements structural analysis of Go source using the
// standard library parser (go/parser, go/ast, go/token). Source code is only
// parsed, never compiled or executed.
package golang

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/language"
)

const (
	maxIdents      = 256
	maxTypeLines   = 80
	maxValueLines  = 40
	keepValueLines = 30
)

// Analyzer is the Go AST analyzer.
type Analyzer struct{}

// New returns a Go analyzer.
func New() *Analyzer { return &Analyzer{} }

// Name implements language.Analyzer.
func (*Analyzer) Name() string { return "go-ast" }

// Supports implements language.Analyzer.
func (*Analyzer) Supports(rel string) bool { return strings.HasSuffix(rel, ".go") }

// Analyze implements language.Analyzer. Syntax errors do not abort the
// analysis: whatever the parser could recover is returned with a warning.
func (a *Analyzer) Analyze(rel string, src []byte) (*language.FileAnalysis, error) {
	fset := token.NewFileSet()
	f, perr := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	fa := &language.FileAnalysis{
		Path:       rel,
		Language:   "Go",
		Structural: true,
		IsTest:     strings.HasSuffix(rel, "_test.go"),
		Generated:  language.HasGeneratedHeader(src),
		LineCount:  language.CountLines(src),
	}
	if perr != nil {
		fa.Warnings = append(fa.Warnings, describeParseError(perr))
	}
	if f == nil {
		fa.Structural = false
		return fa, nil
	}
	if f.Name != nil {
		fa.Package = f.Name.Name
	}
	w := &walker{fset: fset, fa: fa, aliases: map[string]string{}}
	w.imports(f)
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			w.funcDecl(d)
		case *ast.GenDecl:
			w.genDecl(d)
		}
	}
	w.routes(f)
	return fa, nil
}

func describeParseError(err error) string {
	if list, ok := err.(scanner.ErrorList); ok && len(list) > 0 {
		return fmt.Sprintf("syntax errors (%d); first at line %d: %s; analysis is partial",
			len(list), list[0].Pos.Line, list[0].Msg)
	}
	return "parse error: " + err.Error() + "; analysis is partial"
}

type walker struct {
	fset    *token.FileSet
	fa      *language.FileAnalysis
	aliases map[string]string // local package name -> import path
}

func (w *walker) line(p token.Pos) int {
	if !p.IsValid() {
		return 0
	}
	return w.fset.Position(p).Line
}

var versionSuffix = regexp.MustCompile(`^v[0-9]+$`)

func defaultAlias(importPath string) string {
	parts := strings.Split(importPath, "/")
	base := parts[len(parts)-1]
	if versionSuffix.MatchString(base) && len(parts) > 1 {
		base = parts[len(parts)-2]
	}
	if i := strings.Index(base, ".v"); i > 0 {
		base = base[:i]
	}
	base = strings.TrimPrefix(base, "go-")
	base = strings.TrimSuffix(base, "-go")
	return strings.ReplaceAll(base, "-", "_")
}

func (w *walker) imports(f *ast.File) {
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		w.fa.Imports = append(w.fa.Imports, language.Import{Path: p, Alias: alias, Line: w.line(spec.Pos())})
		switch alias {
		case "_", ".":
		case "":
			w.aliases[defaultAlias(p)] = p
		default:
			w.aliases[alias] = p
		}
	}
}

var predeclared = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64
		rune string uint uint8 uint16 uint32 uint64 uintptr any comparable true false iota nil append cap clear close
		complex copy delete imag len make max min new panic print println real recover _`) {
		predeclared[n] = true
	}
}

// collect gathers unqualified identifiers and qualified package references
// used inside n. Selector names, struct field names and parameter names are
// skipped so the result approximates "package level names this code uses".
func (w *walker) collect(n ast.Node) ([]string, []language.Ref) {
	seen := map[string]struct{}{}
	usedRefs := map[language.Ref]struct{}{}
	var refs []language.Ref
	var visit func(ast.Node) bool
	visit = func(x ast.Node) bool {
		switch v := x.(type) {
		case *ast.SelectorExpr:
			if id, ok := v.X.(*ast.Ident); ok {
				if p, ok := w.aliases[id.Name]; ok {
					r := language.Ref{Pkg: p, Name: v.Sel.Name}
					if _, dup := usedRefs[r]; !dup {
						usedRefs[r] = struct{}{}
						r.Line = w.line(v.Pos())
						refs = append(refs, r)
					}
					return false
				}
			}
			ast.Inspect(v.X, visit)
			return false
		case *ast.KeyValueExpr:
			if _, ok := v.Key.(*ast.Ident); !ok {
				ast.Inspect(v.Key, visit)
			}
			ast.Inspect(v.Value, visit)
			return false
		case *ast.Field:
			if v.Type != nil {
				ast.Inspect(v.Type, visit)
			}
			return false
		case *ast.Ident:
			if !predeclared[v.Name] && len(seen) < maxIdents*2 {
				seen[v.Name] = struct{}{}
			}
		}
		return true
	}
	ast.Inspect(n, visit)
	idents := make([]string, 0, len(seen))
	for k := range seen {
		idents = append(idents, k)
	}
	sort.Strings(idents)
	if len(idents) > maxIdents {
		idents = idents[:maxIdents]
	}
	return idents, refs
}

func (w *walker) print(node ast.Node) string {
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 4}
	if err := cfg.Fprint(&buf, w.fset, node); err != nil {
		return ""
	}
	return buf.String()
}

var collapseWS = regexp.MustCompile(`\s*\n\s*`)

// oneLine collapses a multi-line parameter list into a single line when the
// result stays reasonably short.
func oneLine(sig string) string {
	if !strings.Contains(sig, "\n") {
		return sig
	}
	c := collapseWS.ReplaceAllString(sig, " ")
	c = strings.ReplaceAll(c, "( ", "(")
	c = strings.ReplaceAll(c, ", )", ")")
	c = strings.ReplaceAll(c, ",)", ")")
	if len(c) <= 160 {
		return c
	}
	return sig
}

func truncateLines(text string, max, keep int) string {
	lines := strings.Split(text, "\n")
	if len(lines) <= max {
		return text
	}
	return strings.Join(lines[:keep], "\n") + fmt.Sprintf("\n\t// ... %d more lines omitted", len(lines)-keep)
}

func recvTypeName(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

func isTestName(name string) bool {
	for _, p := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		if strings.HasPrefix(name, p) {
			rest := name[len(p):]
			return rest == "" || !(rest[0] >= 'a' && rest[0] <= 'z')
		}
	}
	return false
}

func docText(g *ast.CommentGroup) string {
	if g == nil {
		return ""
	}
	return strings.TrimSpace(g.Text())
}

func (w *walker) funcDecl(d *ast.FuncDecl) {
	if d.Name == nil || d.Type == nil {
		return
	}
	sym := language.Symbol{
		Name:     d.Name.Name,
		Kind:     language.KindFunc,
		Doc:      docText(d.Doc),
		DeclLine: w.line(d.Pos()),
		EndLine:  w.line(d.End()),
		Exported: ast.IsExported(d.Name.Name),
	}
	sym.StartLine = sym.DeclLine
	if d.Doc != nil {
		sym.StartLine = w.line(d.Doc.Pos())
	}
	if d.Recv != nil && len(d.Recv.List) > 0 {
		sym.Kind = language.KindMethod
		sym.Recv = recvTypeName(d.Recv.List[0].Type)
	} else if w.fa.IsTest && isTestName(d.Name.Name) {
		sym.Kind = language.KindTest
	}
	sig := w.print(&ast.FuncDecl{Recv: d.Recv, Name: d.Name, Type: d.Type})
	sym.Signature = oneLine(strings.TrimSpace(sig))
	sym.Idents, sym.Uses = w.collect(d)
	w.fa.Symbols = append(w.fa.Symbols, sym)
}

func (w *walker) genDecl(d *ast.GenDecl) {
	switch d.Tok {
	case token.TYPE:
		for _, spec := range d.Specs {
			if ts, ok := spec.(*ast.TypeSpec); ok {
				w.typeSpec(d, ts)
			}
		}
	case token.CONST, token.VAR:
		w.valueDecl(d)
	}
}

func (w *walker) typeSpec(d *ast.GenDecl, ts *ast.TypeSpec) {
	doc := ts.Doc
	if doc == nil && len(d.Specs) == 1 {
		doc = d.Doc
	}
	cp := *ts
	cp.Doc = nil
	text := w.print(&ast.GenDecl{Tok: token.TYPE, Specs: []ast.Spec{&cp}})
	sym := language.Symbol{
		Name:      ts.Name.Name,
		Kind:      language.KindType,
		Doc:       docText(doc),
		Signature: truncateLines(strings.TrimSpace(text), maxTypeLines, maxTypeLines-20),
		DeclLine:  w.line(ts.Pos()),
		EndLine:   w.line(ts.End()),
		Exported:  ast.IsExported(ts.Name.Name),
	}
	sym.StartLine = sym.DeclLine
	if doc != nil {
		sym.StartLine = w.line(doc.Pos())
	}
	if len(d.Specs) == 1 {
		sym.DeclLine = w.line(d.Pos())
		if doc == nil {
			sym.StartLine = sym.DeclLine
		}
	}
	if !ts.Assign.IsValid() {
		switch t := ts.Type.(type) {
		case *ast.StructType:
			sym.Kind = language.KindStruct
			sym.Members = fieldNames(t.Fields)
		case *ast.InterfaceType:
			sym.Kind = language.KindInterface
			sym.Members = fieldNames(t.Methods)
		}
	}
	sym.Idents, sym.Uses = w.collect(ts.Type)
	w.fa.Symbols = append(w.fa.Symbols, sym)
}

func fieldNames(fl *ast.FieldList) []string {
	if fl == nil {
		return nil
	}
	var out []string
	for _, f := range fl.List {
		if len(f.Names) == 0 {
			if n := recvTypeName(f.Type); n != "" {
				out = append(out, n)
			} else if se, ok := f.Type.(*ast.SelectorExpr); ok {
				out = append(out, se.Sel.Name)
			}
			continue
		}
		for _, n := range f.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

func (w *walker) valueDecl(d *ast.GenDecl) {
	var names []string
	exported := false
	for _, spec := range d.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		for _, n := range vs.Names {
			if n.Name == "_" {
				continue
			}
			names = append(names, n.Name)
			exported = exported || ast.IsExported(n.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	cp := *d
	cp.Doc = nil
	kind := language.KindConst
	if d.Tok == token.VAR {
		kind = language.KindVar
	}
	text := truncateLines(strings.TrimSpace(w.print(&cp)), maxValueLines, keepValueLines)
	sym := language.Symbol{
		Name:      names[0],
		Names:     names,
		Kind:      kind,
		Doc:       docText(d.Doc),
		Signature: text,
		DeclLine:  w.line(d.Pos()),
		EndLine:   w.line(d.End()),
		Exported:  exported,
	}
	sym.StartLine = sym.DeclLine
	if d.Doc != nil {
		sym.StartLine = w.line(d.Doc.Pos())
	}
	sym.Idents, sym.Uses = w.collect(d)
	w.fa.Symbols = append(w.fa.Symbols, sym)
}
