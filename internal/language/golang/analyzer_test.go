package golang

import (
	"strings"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/language"
)

const sample = `package shop

import (
	"context"
	"net/http"
	cfg "example.com/shop/internal/config"
	"example.com/shop/internal/store"
	_ "embed"
)

// MaxItems limits carts.
const MaxItems = 50

const (
	Red Color = iota
	Green
	Blue
)

var ErrEmpty = errors.New("empty")

var _ Store = (*memStore)(nil)

// Color is a paint color.
type Color int

type Alias = map[string]int

// Store persists things.
type Store interface {
	Get(id int) (*Item, error)
	Put(it *Item) error
	fmt.Stringer
}

// Item is a thing.
type Item struct {
	ID   int
	Name string ` + "`json:\"name\"`" + `
	store.Base
}

// Handle serves a request.
func Handle(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	v := cfg.Load()
	return process(v, ErrEmpty)
}

// Save stores the item.
func (s *memStore) Save(it *Item) (err error) {
	return store.Write(it)
}

func (g *Generic[T]) Add(x T) {}

func TestHandle(t *testing.T) {}
`

func analyze(t *testing.T, name, src string) *language.FileAnalysis {
	t.Helper()
	fa, err := New().Analyze(name, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return fa
}

func find(fa *language.FileAnalysis, name string) *language.Symbol {
	for i := range fa.Symbols {
		if fa.Symbols[i].Name == name {
			return &fa.Symbols[i]
		}
	}
	return nil
}

func TestDeclarations(t *testing.T) {
	fa := analyze(t, "shop/shop.go", sample)
	if fa.Package != "shop" || !fa.Structural || fa.Language != "Go" {
		t.Fatalf("%+v", fa)
	}
	h := find(fa, "Handle")
	if h == nil || h.Kind != language.KindFunc || !h.Exported {
		t.Fatalf("Handle: %+v", h)
	}
	if h.Signature != "func Handle(ctx context.Context, w http.ResponseWriter, r *http.Request) error" {
		t.Errorf("signature: %q", h.Signature)
	}
	if strings.Contains(h.Signature, "{") || h.Doc != "Handle serves a request." {
		t.Errorf("signature must not contain the body; doc=%q", h.Doc)
	}
	if h.DeclLine != 44 || h.StartLine != 43 || h.EndLine != 47 {
		t.Errorf("lines: %+v", h)
	}
	s := find(fa, "Save")
	if s == nil || s.Kind != language.KindMethod || s.Recv != "memStore" || !strings.HasPrefix(s.Signature, "func (s *memStore) Save(it *Item) (err error)") {
		t.Errorf("Save: %+v", s)
	}
	if g := find(fa, "Add"); g == nil || g.Recv != "Generic" {
		t.Errorf("generic receiver: %+v", g)
	}
	if st := find(fa, "Item"); st == nil || st.Kind != language.KindStruct || strings.Join(st.Members, ",") != "ID,Name,Base" ||
		!strings.Contains(st.Signature, "`json:\"name\"`") {
		t.Errorf("Item: %+v", st)
	}
	if in := find(fa, "Store"); in == nil || in.Kind != language.KindInterface || strings.Join(in.Members, ",") != "Get,Put,Stringer" {
		t.Errorf("Store: %+v", in)
	}
	if a := find(fa, "Alias"); a == nil || a.Kind != language.KindType || !strings.Contains(a.Signature, "= map[string]int") {
		t.Errorf("Alias: %+v", a)
	}
	if c := find(fa, "Color"); c == nil || c.Kind != language.KindType || c.Doc != "Color is a paint color." {
		t.Errorf("Color: %+v", c)
	}
	if k := find(fa, "MaxItems"); k == nil || k.Kind != language.KindConst || !strings.Contains(k.Signature, "= 50") {
		t.Errorf("MaxItems: %+v", k)
	}
	if grp := find(fa, "Red"); grp == nil || strings.Join(grp.Names, ",") != "Red,Green,Blue" || !strings.Contains(grp.Signature, "iota") {
		t.Errorf("const group: %+v", grp)
	}
	if v := find(fa, "ErrEmpty"); v == nil || v.Kind != language.KindVar {
		t.Errorf("ErrEmpty: %+v", v)
	}
	if find(fa, "_") != nil {
		t.Error("blank interface assertions must be skipped")
	}
	if tf := find(fa, "TestHandle"); tf == nil || tf.Kind != language.KindFunc {
		t.Errorf("TestHandle outside a _test file is an ordinary func: %+v", tf)
	}
}

func TestImportsAndReferences(t *testing.T) {
	fa := analyze(t, "shop/shop.go", sample)
	want := map[string]string{"context": "", "net/http": "", "example.com/shop/internal/config": "cfg", "example.com/shop/internal/store": "", "embed": "_"}
	if len(fa.Imports) != len(want) {
		t.Fatalf("imports: %+v", fa.Imports)
	}
	for _, im := range fa.Imports {
		if alias, ok := want[im.Path]; !ok || alias != im.Alias {
			t.Errorf("import %+v", im)
		}
	}
	h := find(fa, "Handle")
	var uses []string
	for _, u := range h.Uses {
		uses = append(uses, u.Pkg+"."+u.Name)
	}
	joined := strings.Join(uses, " ")
	if !strings.Contains(joined, "example.com/shop/internal/config.Load") || !strings.Contains(joined, "net/http.ResponseWriter") {
		t.Errorf("uses: %v", uses)
	}
	if !contains(h.Idents, "process") || !contains(h.Idents, "ErrEmpty") || contains(h.Idents, "Load") {
		t.Errorf("idents: %v", h.Idents)
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestTestFunctions(t *testing.T) {
	fa := analyze(t, "a/a_test.go", "package a\nfunc TestFoo(t *testing.T) {}\nfunc BenchmarkFoo(b *testing.B) {}\nfunc Testing() {}\nfunc helper() {}\n")
	if !fa.IsTest {
		t.Fatal("IsTest")
	}
	kinds := map[string]language.SymbolKind{}
	for _, s := range fa.Symbols {
		kinds[s.Name] = s.Kind
	}
	if kinds["TestFoo"] != language.KindTest || kinds["BenchmarkFoo"] != language.KindTest || kinds["Testing"] != language.KindFunc || kinds["helper"] != language.KindFunc {
		t.Errorf("%v", kinds)
	}
}

func TestSyntaxErrorsGivePartialResults(t *testing.T) {
	fa := analyze(t, "bad.go", "package bad\n\nfunc Good() int { return 1 }\n\nfunc Broken( {\n\nfunc AlsoGood() {}\n")
	if len(fa.Warnings) == 0 || !strings.Contains(fa.Warnings[0], "partial") {
		t.Errorf("warnings: %v", fa.Warnings)
	}
	if find(fa, "Good") == nil {
		t.Errorf("valid declarations before the error must be recovered: %+v", fa.Symbols)
	}
	if fa.Package != "bad" {
		t.Error("package name")
	}
	hopeless := analyze(t, "x.go", "this is not go at all")
	if len(hopeless.Warnings) == 0 {
		t.Error("expected warning for hopeless input")
	}
}

func TestGeneratedHeader(t *testing.T) {
	if !analyze(t, "g.go", "// Code generated by x; DO NOT EDIT.\npackage g\n").Generated {
		t.Error("generated header")
	}
}

func routesOf(t *testing.T, src string) []language.Route {
	t.Helper()
	return analyze(t, "r.go", src).Routes
}

func TestRoutesNetHTTP(t *testing.T) {
	rs := routesOf(t, `package r
import "net/http"
func Setup(mux *http.ServeMux) {
	http.HandleFunc("/health", Health)
	http.Handle("/static/", http.FileServer(http.Dir(".")))
	mux.HandleFunc("POST /login", h.Login)
	mux.Handle("GET /users/{id}", userHandler{})
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {})
}`)
	if len(rs) != 5 {
		t.Fatalf("routes: %+v", rs)
	}
	if r := rs[0]; r.Method != "ANY" || r.Path != "/health" || r.Handler != "Health" || r.Heuristic || r.Framework != "net/http" || r.Line != 4 {
		t.Errorf("%+v", r)
	}
	if r := rs[2]; r.Method != "POST" || r.Path != "/login" || r.Handler != "h.Login" || !r.Heuristic {
		t.Errorf("%+v", r)
	}
	if r := rs[3]; r.Method != "GET" || r.Path != "/users/{id}" {
		t.Errorf("%+v", r)
	}
	if rs[4].Handler != "func literal" {
		t.Errorf("%+v", rs[4])
	}
}

func TestRoutesRouters(t *testing.T) {
	chi := routesOf(t, `package r
import "github.com/go-chi/chi/v5"
func S(r chi.Router) { r.Get("/a", A); r.Post("/b", mw, B) }`)
	if len(chi) != 2 || chi[0].Method != "GET" || chi[1].Handler != "B" || chi[0].Framework != "chi" || !chi[0].Heuristic {
		t.Errorf("chi: %+v", chi)
	}
	gin := routesOf(t, `package r
import "github.com/gin-gonic/gin"
func S(e *gin.Engine) { e.GET("/x", X); e.DELETE("/y/:id", Y) }`)
	if len(gin) != 2 || gin[1].Method != "DELETE" || gin[1].Framework != "gin" {
		t.Errorf("gin: %+v", gin)
	}
	echo := routesOf(t, `package r
import "github.com/labstack/echo/v4"
func S(e *echo.Echo) { e.POST("/e", E) }`)
	fiber := routesOf(t, `package r
import "github.com/gofiber/fiber/v2"
func S(a *fiber.App) { a.Get("/f", F) }`)
	if len(echo) != 1 || echo[0].Framework != "echo" || len(fiber) != 1 || fiber[0].Framework != "fiber" {
		t.Errorf("echo/fiber: %+v %+v", echo, fiber)
	}
	gorilla := routesOf(t, `package r
import "github.com/gorilla/mux"
func S(r *mux.Router) { r.HandleFunc("/g", G).Methods("PUT") }`)
	if len(gorilla) != 1 || gorilla[0].Method != "PUT" || gorilla[0].Framework != "gorilla/mux" {
		t.Errorf("gorilla: %+v", gorilla)
	}
}

func TestRoutesAreNotInvented(t *testing.T) {
	cases := map[string]string{
		"verb call without router import": `package r
import "fmt"
func f(c *Cache) { c.Get("/path", fallback); fmt.Println() }`,
		"non literal path": `package r
import "github.com/go-chi/chi/v5"
func f(r chi.Router, p string) { r.Get(p, H) }`,
		"path without leading slash": `package r
import "github.com/go-chi/chi/v5"
func f(r chi.Router) { r.Get("key", H) }`,
		"too few args": `package r
import "net/http"
func f(m *http.ServeMux) { m.HandleFunc("/x") }`,
		"no routing import at all": `package r
func f(m *Mux) { m.HandleFunc("/x", H) }`,
		"map get": `package r
import "net/http"
func f(m map[string]int) { _ = m["/x"]; _ = http.StatusOK }`,
	}
	for name, src := range cases {
		if rs := routesOf(t, src); len(rs) != 0 {
			t.Errorf("%s: unexpected routes %+v", name, rs)
		}
	}
}
