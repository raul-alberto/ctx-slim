package index

import (
	"strings"
	"unicode"
)

var foldMap = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ç': "c",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ì': "i", 'í': "i", 'î': "i", 'ï': "i",
	'ñ': "n", 'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ý': "y", 'ÿ': "y", 'ß': "ss",
}

// Normalize lower-cases, strips common Latin diacritics (so "autenticação"
// matches "autenticacao") and applies a very light plural stem.
func Normalize(w string) string {
	w = strings.ToLower(w)
	needsFold := false
	for _, r := range w {
		if r > unicode.MaxASCII {
			needsFold = true
			break
		}
	}
	if needsFold {
		var b strings.Builder
		for _, r := range w {
			if f, ok := foldMap[r]; ok {
				b.WriteString(f)
			} else {
				b.WriteRune(r)
			}
		}
		w = b.String()
	}
	n := len(w)
	switch {
	case n > 4 && strings.HasSuffix(w, "ies"):
		return w[:n-3] + "y"
	case n > 5 && strings.HasSuffix(w, "ais"): // pt: credenciais -> credencial
		return w[:n-3] + "al"
	case n > 5 && strings.HasSuffix(w, "oes"): // pt: questoes -> questao
		return w[:n-3] + "ao"
	case n > 4 && strings.HasSuffix(w, "sses"):
		return w[:n-2]
	case n > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") &&
		!strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is"):
		return w[:n-1]
	}
	return w
}

// SplitIdent splits an identifier into words, preserving case:
// "HTTPServer" -> [HTTP Server], "user_id" -> [user id], "loginHandler" -> [login Handler].
func SplitIdent(s string) []string {
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case len(cur) > 0:
			prev := cur[len(cur)-1]
			switch {
			case unicode.IsLower(prev) && unicode.IsUpper(r):
				flush()
			case unicode.IsUpper(prev) && unicode.IsUpper(r) && i+1 < len(rs) && unicode.IsLower(rs[i+1]):
				flush()
			case unicode.IsDigit(prev) != unicode.IsDigit(r):
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return parts
}

// Words returns the identifier-like tokens of text (letters, digits and
// underscores), preserving case and order.
func Words(text string) []string {
	var out []string
	start := -1
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, text[start:i])
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, text[start:])
	}
	return out
}

// Terms returns the normalised search terms of one token: the whole token plus
// its identifier pieces. Very short terms and pure numbers are dropped.
func Terms(tok string) []string {
	var out []string
	pieces := SplitIdent(tok)
	add := func(t string) {
		if len([]rune(t)) < 3 {
			return
		}
		digits := true
		for _, r := range t {
			if !unicode.IsDigit(r) {
				digits = false
				break
			}
		}
		if !digits {
			out = append(out, Normalize(t))
		}
	}
	if len(pieces) > 1 {
		add(strings.ToLower(strings.Join(pieces, "")))
	}
	for _, p := range pieces {
		add(p)
	}
	return out
}
