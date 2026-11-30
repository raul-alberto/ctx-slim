// Package tokenizer provides offline token *estimation*. Estimates are
// approximate: real tokenizers differ per model, so results must always be
// presented as approximate and never as exact model token counts.
package tokenizer

import (
	"unicode"
	"unicode/utf8"
)

// Estimator estimates the number of tokens of a text. Implementations must be
// deterministic and work offline.
type Estimator interface {
	// Name identifies the estimation method, e.g. "heuristic-v1".
	Name() string
	// Estimate returns an approximate token count.
	Estimate(text string) int
}

// Stats combines exact text measurements with an approximate token count.
type Stats struct {
	Tokens    int // approximate
	Bytes     int // exact UTF-8 bytes
	Chars     int // exact runes
	Words     int // exact whitespace separated fields
	Lines     int // exact
	Estimator string
}

// Measure computes Stats for text using e.
func Measure(e Estimator, text string) Stats {
	st := Stats{Tokens: e.Estimate(text), Bytes: len(text), Estimator: e.Name()}
	inWord := false
	for _, r := range text {
		st.Chars++
		if unicode.IsSpace(r) {
			inWord = false
		} else if !inWord {
			inWord = true
			st.Words++
		}
		if r == '\n' {
			st.Lines++
		}
	}
	if len(text) > 0 && text[len(text)-1] != '\n' {
		st.Lines++
	}
	return st
}

// Heuristic is the built-in estimator ("heuristic-v1"). It models common BPE
// behaviour: roughly one token per four bytes of a letter run, one token per
// three digits, one per punctuation character, one per newline and one per
// indentation run. It leans slightly high for source code. Typical error
// against real model tokenizers is tens of percent, in either direction.
type Heuristic struct{}

// Name implements Estimator.
func (Heuristic) Name() string { return "heuristic-v1" }

// Estimate implements Estimator in a single pass over text.
func (Heuristic) Estimate(text string) int {
	tokens := 0
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c < utf8.RuneSelf:
			switch {
			case isASCIILetter(c):
				j := i + 1
				for j < len(text) && isASCIILetter(text[j]) {
					j++
				}
				tokens += ceilDiv(j-i, 4)
				i = j
			case c >= '0' && c <= '9':
				j := i + 1
				for j < len(text) && text[j] >= '0' && text[j] <= '9' {
					j++
				}
				tokens += ceilDiv(j-i, 3)
				i = j
			case c == '\n':
				tokens++
				i++
			case c == ' ' || c == '\t' || c == '\r':
				j := i + 1
				for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r') {
					j++
				}
				if j-i >= 2 {
					tokens++ // indentation / alignment run; a single space merges into the next word
				}
				i = j
			default: // punctuation and symbols; long identical runs ("====") compress
				j := i + 1
				for j < len(text) && text[j] == c {
					j++
				}
				if n := j - i; n >= 3 {
					tokens += ceilDiv(n, 2)
				} else {
					tokens += n
				}
				i = j
			}
		default:
			r, size := utf8.DecodeRuneInString(text[i:])
			switch {
			case r == utf8.RuneError && size == 1:
				tokens++
				i++
			case unicode.IsLetter(r) && isWideScript(r):
				tokens++
				i += size
			case unicode.IsLetter(r) || unicode.Is(unicode.Mn, r):
				// accented Latin / Cyrillic / Greek words: count bytes like letter runs
				j := i + size
				for j < len(text) {
					r2, s2 := utf8.DecodeRuneInString(text[j:])
					if !(unicode.IsLetter(r2) || unicode.Is(unicode.Mn, r2)) || isWideScript(r2) || r2 == utf8.RuneError {
						break
					}
					j += s2
				}
				tokens += ceilDiv(j-i, 4)
				i = j
			case unicode.IsSpace(r):
				i += size
			default: // emoji and other symbols
				tokens += 2
				i += size
			}
		}
	}
	return tokens
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isWideScript(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }
