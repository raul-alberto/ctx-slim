// Package ranking turns a free-form task description into a query and ranks
// indexed files with a transparent, deterministic scoring system. No network,
// embeddings or model calls are involved.
package ranking

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/raul-alberto/ctx-slim/internal/index"
)

// Diagnostic is a file:line reference found in the task (compiler error,
// stack trace frame, ...), resolved against the repository.
type Diagnostic struct {
	Path string
	Line int
}

// Task is the parsed task description.
type Task struct {
	Text        string
	Diagnostics []Diagnostic
	Paths       []string // repository files explicitly referenced (sorted)
	Ambiguous   map[string]bool
	Unresolved  []string // path-like strings that matched no repository file
	Identifiers []string // code-like identifiers, case preserved, in order
	Keywords    []string // normalised search terms
}

var (
	diagRe   = regexp.MustCompile(`((?:[A-Za-z]:)?[\w@+./\\-]*[\w@+-]\.[A-Za-z0-9]{1,8}):(\d+)(?::(\d+))?`)
	pyRe     = regexp.MustCompile(`File "([^"]+)", line (\d+)`)
	pathRe   = regexp.MustCompile(`(?:[A-Za-z]:)?(?:[\w@+.-]+[/\\])+[\w@+.-]+\.[A-Za-z0-9]{1,8}`)
	bareRe   = regexp.MustCompile(`\b[\w-]+\.(?:go|py|ts|tsx|js|jsx|mjs|rs|java|kt|c|h|cpp|hpp|cs|rb|php|swift|md|yaml|yml|json|toml|sql|sh|ps1|html|css|vue|proto|tf)\b`)
	stopList = `the and for with that this from have has had not are was were but you your can could would should will when what which while where who whom why how
		its into onto out off over under then than them they there these those about after before also been being both each other some such only own same too very just
		get gets got getting set sets use used using make makes made need needs want wants like see seen try tries trying does doing done did
		fix fixes fixed bug bugs issue issues problem problems error errors fail fails failed failing failure crash crashes crashed wrong broken work works working
		return returns returned returning happen happens happening seem seems please help code file files function method methods line lines expected actual
		unexpected something anything nothing everything case cases way thing things new old now still again always never
		que para com uma uns umas não nao mais como mas foi são sao tem ter está esta estão isso isto esse essa dos das nos nas pelo pela quando onde porque erro falha problema
		corrigir resolver quer preciso funciona
		los las del por con para una uno unos unas pero como cuando donde porque error fallo problema
		les des est une pour dans sur avec pas qui que quand erreur
		der die das und ist nicht mit für auf ein eine fehler`
)

var stopwords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(stopList) {
		m[index.Normalize(w)] = true
		m[w] = true
	}
	return m
}()

// IsStopword reports whether w (any case) is a stop word.
func IsStopword(w string) bool { return stopwords[strings.ToLower(w)] || stopwords[index.Normalize(w)] }

const (
	maxIdentifiers = 40
	maxKeywords    = 80
)

type pathIndex struct {
	set    map[string]bool
	byBase map[string][]string
}

func newPathIndex(paths []string) *pathIndex {
	pi := &pathIndex{set: map[string]bool{}, byBase: map[string][]string{}}
	for _, p := range paths {
		pi.set[p] = true
		b := path.Base(p)
		pi.byBase[b] = append(pi.byBase[b], p)
	}
	return pi
}

// resolve maps a path-like string to repository files by longest matching
// suffix. It never touches the filesystem, so it cannot be used to probe files
// outside the repository.
func (pi *pathIndex) resolve(cand string) []string {
	cand = strings.Trim(strings.ReplaceAll(cand, `\`, "/"), `"'`+"`()[]<>,;")
	cand = strings.TrimPrefix(cand, "./")
	segs := strings.Split(cand, "/")
	var clean []string
	for _, s := range segs {
		if s != "" && s != "." && s != ".." && !(len(s) == 2 && s[1] == ':') {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	base := clean[len(clean)-1]
	candidates := pi.byBase[base]
	if len(candidates) == 0 {
		return nil
	}
	for k := 0; k < len(clean); k++ {
		suffix := strings.Join(clean[k:], "/")
		var m []string
		for _, p := range candidates {
			if p == suffix || strings.HasSuffix(p, "/"+suffix) {
				m = append(m, p)
			}
		}
		if len(m) > 0 {
			return m
		}
	}
	return nil
}

// ParseTask extracts diagnostics, paths, identifiers and keywords. repoPaths
// are the indexed file paths used to verify path-like strings.
func ParseTask(text string, repoPaths []string) *Task {
	t := &Task{Text: text, Ambiguous: map[string]bool{}}
	pi := newPathIndex(repoPaths)
	pathSet := map[string]bool{}
	unresolved := map[string]bool{}
	seenDiag := map[Diagnostic]bool{}

	repl := map[string]string{}
	addPath := func(cand string, line int) {
		raw := cand
		m := pi.resolve(cand)
		if len(m) == 0 {
			clean := strings.ReplaceAll(cand, `\`, "/")
			if (strings.ContainsAny(cand, "/\\") || line > 0) && !strings.Contains(clean, "://") && !hostLike(clean) {
				unresolved[clean] = true
			}
			return
		}
		if len(m) > 3 {
			return
		}
		if len(m) == 1 && isAbsPath(raw) {
			repl[raw] = m[0] // never leak absolute local paths into the package
		}
		for _, p := range m {
			pathSet[p] = true
			if len(m) > 1 {
				t.Ambiguous[p] = true
			}
			if line > 0 {
				d := Diagnostic{Path: p, Line: line}
				if !seenDiag[d] {
					seenDiag[d] = true
					t.Diagnostics = append(t.Diagnostics, d)
				}
			}
		}
	}
	for _, m := range diagRe.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[2])
		addPath(m[1], n)
	}
	for _, m := range pyRe.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[2])
		addPath(m[1], n)
	}
	for _, m := range pathRe.FindAllString(text, -1) {
		addPath(m, 0)
	}
	for _, m := range bareRe.FindAllString(text, -1) {
		addPath(m, 0)
	}
	for p := range pathSet {
		t.Paths = append(t.Paths, p)
	}
	sort.Strings(t.Paths)
	for p := range unresolved {
		t.Unresolved = append(t.Unresolved, p)
	}
	sort.Strings(t.Unresolved)
	sort.SliceStable(t.Diagnostics, func(i, j int) bool {
		if t.Diagnostics[i].Path != t.Diagnostics[j].Path {
			return t.Diagnostics[i].Path < t.Diagnostics[j].Path
		}
		return t.Diagnostics[i].Line < t.Diagnostics[j].Line
	})

	keys := make([]string, 0, len(repl))
	for k := range repl {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		t.Text = strings.ReplaceAll(t.Text, k, repl[k])
	}

	t.extractWords(text)
	return t
}

func hostLike(s string) bool {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		switch strings.ToLower(s[i+1:]) {
		case "com", "org", "net", "io", "dev", "edu", "gov", "pt", "br":
			return true
		}
	}
	return false
}

var driveRe = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

func isAbsPath(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || driveRe.MatchString(p)
}

type wordTok struct {
	text       string
	start, end int
}

func scanWords(text string) []wordTok {
	var out []wordTok
	start := -1
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, wordTok{text[start:i], start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, wordTok{text[start:], start, len(text)})
	}
	return out
}

func isCodeLike(tok wordTok, text string) bool {
	w := tok.text
	hasLower, hasUpper, humps := false, false, 0
	prevLower := false
	for _, r := range w {
		switch {
		case unicode.IsLower(r):
			hasLower, prevLower = true, true
		case unicode.IsUpper(r):
			hasUpper = true
			if prevLower {
				humps++
			}
			prevLower = false
		default:
			prevLower = false
		}
	}
	if strings.Contains(w, "_") && strings.Trim(w, "_") != "" && (hasLower || hasUpper) {
		return true
	}
	if hasLower && hasUpper && (humps >= 1 || unicode.IsUpper([]rune(w)[0])) && len(w) > 3 {
		if humps >= 1 {
			return true
		}
	}
	if tok.end < len(text) && text[tok.end] == '(' && len(w) >= 3 {
		return true
	}
	if unicode.IsUpper([]rune(w)[0]) && len(w) >= 3 { // qualified names such as Handler.Login
		before := tok.start >= 2 && text[tok.start-1] == '.' && unicode.IsLetter(rune(text[tok.start-2]))
		after := tok.end+1 < len(text) && text[tok.end] == '.' && unicode.IsLetter(rune(text[tok.end+1]))
		if before || after {
			return true
		}
	}
	if tok.start > 0 && tok.end < len(text) && text[tok.start-1] == '`' && text[tok.end] == '`' {
		return true
	}
	return false
}

func (t *Task) extractWords(text string) {
	seenIdent := map[string]bool{}
	seenKw := map[string]bool{}
	addKw := func(k string) {
		if !seenKw[k] && len(t.Keywords) < maxKeywords {
			seenKw[k] = true
			t.Keywords = append(t.Keywords, k)
		}
	}
	for _, tok := range scanWords(text) {
		code := isCodeLike(tok, text)
		if code && !seenIdent[tok.text] && len(t.Identifiers) < maxIdentifiers {
			seenIdent[tok.text] = true
			t.Identifiers = append(t.Identifiers, tok.text)
		}
		if !code && IsStopword(tok.text) {
			continue
		}
		for _, term := range index.Terms(tok.text) {
			if IsStopword(term) {
				continue
			}
			addKw(term)
		}
	}
}

// WholeTerm returns the normalised "whole identifier" term used to look up an
// identifier in the index (e.g. "UserSession" -> "usersession").
func WholeTerm(ident string) string {
	ts := index.Terms(ident)
	if len(ts) == 0 {
		return ""
	}
	return ts[0]
}
