package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/language"
)

var routerImports = []struct{ prefix, name string }{
	{"github.com/go-chi/chi", "chi"},
	{"github.com/gin-gonic/gin", "gin"},
	{"github.com/labstack/echo", "echo"},
	{"github.com/gofiber/fiber", "fiber"},
	{"github.com/gorilla/mux", "gorilla/mux"},
	{"github.com/julienschmidt/httprouter", "httprouter"},
}

var verbMethods = map[string]string{
	"Get": "GET", "Post": "POST", "Put": "PUT", "Delete": "DELETE", "Patch": "PATCH",
	"Head": "HEAD", "Options": "OPTIONS", "Connect": "CONNECT", "Trace": "TRACE", "Any": "ANY",
	"GET": "GET", "POST": "POST", "PUT": "PUT", "DELETE": "DELETE", "PATCH": "PATCH",
	"HEAD": "HEAD", "OPTIONS": "OPTIONS", "CONNECT": "CONNECT", "TRACE": "TRACE", "ANY": "ANY",
}

var httpMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true,
	"HEAD": true, "OPTIONS": true, "CONNECT": true, "TRACE": true}

// routes detects route registrations conservatively. A call is reported only
// when its first argument is a string literal path starting with "/" and the
// file imports net/http or a known router package. Without type information
// the receiver type is unknown, so everything except direct http.Handle /
// http.HandleFunc calls is flagged as heuristic. Group prefixes (e.g. gin's
// Group("/api")) are not resolved: the literal path is reported as written.
func (w *walker) routes(f *ast.File) {
	framework := ""
	hasHTTP := false
	for _, imp := range w.fa.Imports {
		if imp.Path == "net/http" {
			hasHTTP = true
		}
		if framework == "" {
			for _, ri := range routerImports {
				if strings.HasPrefix(imp.Path, ri.prefix) {
					framework = ri.name
					break
				}
			}
		}
	}
	if !hasHTTP && framework == "" {
		return
	}
	methods := map[*ast.CallExpr]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		name := sel.Sel.Name
		if name == "Methods" { // gorilla/mux: r.HandleFunc("/x", h).Methods("GET")
			if inner, ok := sel.X.(*ast.CallExpr); ok && len(call.Args) > 0 {
				if m, ok := stringLit(call.Args[0]); ok {
					methods[inner] = strings.ToUpper(m)
				}
			}
			return true
		}
		httpLike := name == "Handle" || name == "HandleFunc"
		verb, isVerb := verbMethods[name]
		if (!httpLike && !isVerb) || len(call.Args) < 2 {
			return true
		}
		pattern, ok := stringLit(call.Args[0])
		if !ok {
			return true
		}
		method, p := "ANY", pattern
		if httpLike {
			if i := strings.IndexByte(pattern, ' '); i > 0 && httpMethods[pattern[:i]] {
				method, p = pattern[:i], strings.TrimSpace(pattern[i+1:])
			}
			if m, ok := methods[call]; ok {
				method = m
			}
		} else {
			method = verb
		}
		if !strings.HasPrefix(p, "/") {
			return true
		}
		r := language.Route{Method: method, Path: p, Handler: handlerName(call.Args[len(call.Args)-1]),
			Line: w.fset.Position(call.Pos()).Line, Heuristic: true}
		id, isIdent := sel.X.(*ast.Ident)
		switch {
		case httpLike && isIdent && w.aliases[id.Name] == "net/http":
			r.Framework, r.Heuristic = "net/http", false
		case framework != "":
			r.Framework = framework
		case httpLike && hasHTTP:
			r.Framework = "net/http (ServeMux)"
		default:
			return true // verb-style call without a known router import: not a route
		}
		w.fa.Routes = append(w.fa.Routes, r)
		return true
	})
}

func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

func handlerName(e ast.Expr) string {
	if _, ok := e.(*ast.FuncLit); ok {
		return "func literal"
	}
	return types.ExprString(e)
}
