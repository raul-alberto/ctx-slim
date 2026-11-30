// Package ignore implements a small, documented subset of .gitignore syntax
// used by .ctx-slimignore and the --include/--exclude flags.
//
// Supported syntax:
//
//   - Blank lines and lines starting with '#' are ignored ("\#" matches a literal '#').
//   - A leading '!' negates the pattern (re-includes a path). The last matching
//     pattern wins. As in Git, a path cannot be re-included when one of its
//     parent directories is excluded.
//   - A trailing '/' restricts the pattern to directories.
//   - A pattern without '/' (other than a trailing one) matches at any depth.
//   - A pattern with a leading or inner '/' is anchored to the repository root.
//   - '*' matches any run of characters except '/', '?' matches one character
//     except '/', '[abc]' / '[!abc]' / '[a-z]' match character classes.
//   - '**' as a whole path segment matches zero or more directories
//     ("**/x", "a/**/b", "a/**").
//   - '\' escapes the next character.
//
// Not supported: nested ignore files, and Git's more obscure edge cases.
package ignore

import (
	"fmt"
	"regexp"
	"strings"
)

type rule struct {
	re      *regexp.Regexp
	negate  bool
	dirOnly bool
	raw     string
}

// Matcher evaluates an ordered list of ignore rules.
type Matcher struct {
	rules []rule
}

// Parse compiles the content of an ignore file. Invalid lines are skipped and
// reported in the returned errors; the matcher is always usable.
func Parse(content string) (*Matcher, []error) {
	return FromPatterns(strings.Split(content, "\n"))
}

// FromPatterns compiles individual pattern lines.
func FromPatterns(lines []string) (*Matcher, []error) {
	m := &Matcher{}
	var errs []error
	for i, line := range lines {
		r, skip, err := compile(strings.TrimRight(line, "\r"))
		if err != nil {
			errs = append(errs, fmt.Errorf("pattern %d (%q): %w", i+1, strings.TrimSpace(line), err))
			continue
		}
		if skip {
			continue
		}
		m.rules = append(m.rules, r)
	}
	return m, errs
}

// Empty reports whether the matcher has no rules.
func (m *Matcher) Empty() bool { return m == nil || len(m.rules) == 0 }

// Match reports whether rel (slash separated, relative to the root) is ignored
// by the rules, without considering its parent directories.
func (m *Matcher) Match(rel string, isDir bool) bool {
	if m.Empty() {
		return false
	}
	ignored := false
	for _, r := range m.rules {
		if r.dirOnly && !isDir {
			continue
		}
		if r.re.MatchString(rel) {
			ignored = !r.negate
		}
	}
	return ignored
}

// MatchPath is like Match but also treats a path as ignored when any parent
// directory is ignored.
func (m *Matcher) MatchPath(rel string, isDir bool) bool {
	if m.Empty() {
		return false
	}
	for i := 0; i < len(rel); i++ {
		if rel[i] == '/' && m.Match(rel[:i], true) {
			return true
		}
	}
	return m.Match(rel, isDir)
}

func compile(line string) (rule, bool, error) {
	line = strings.TrimRight(line, " \t")
	if line == "" || line[0] == '#' {
		return rule{}, true, nil
	}
	r := rule{raw: line}
	switch {
	case strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`):
		line = line[1:]
	case line[0] == '!':
		r.negate = true
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		r.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	anchored := strings.HasPrefix(line, "/")
	line = strings.TrimLeft(line, "/")
	if line == "" {
		return rule{}, false, fmt.Errorf("empty pattern")
	}
	if strings.Contains(line, "/") {
		anchored = true
	}
	body, err := globToRegexp(line)
	if err != nil {
		return rule{}, false, err
	}
	prefix := "(?:^|.*/)"
	if anchored {
		prefix = "^"
	}
	re, err := regexp.Compile(prefix + body + "$")
	if err != nil {
		return rule{}, false, err
	}
	r.re = re
	return r, false, nil
}

func globToRegexp(g string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(g); {
		c := g[i]
		switch c {
		case '*':
			if i+1 < len(g) && g[i+1] == '*' {
				atStart := i == 0 || g[i-1] == '/'
				j := i + 2
				atEnd := j == len(g)
				if atStart && j < len(g) && g[j] == '/' {
					b.WriteString("(?:.*/)?")
					i = j + 1
					continue
				}
				if atStart && atEnd {
					b.WriteString(".*")
					i = j
					continue
				}
				b.WriteString("[^/]*")
				i = j
				continue
			}
			b.WriteString("[^/]*")
			i++
		case '?':
			b.WriteString("[^/]")
			i++
		case '[':
			end := strings.IndexByte(g[i+1:], ']')
			if end < 0 {
				return "", fmt.Errorf("unterminated character class")
			}
			if end == 0 {
				return "", fmt.Errorf("empty character class")
			}
			class := g[i+1 : i+1+end]
			if class[0] == '!' {
				class = "^" + class[1:]
			}
			class = strings.ReplaceAll(class, `\`, `\\`)
			b.WriteString("[" + class + "]")
			i += end + 2
		case '\\':
			if i+1 >= len(g) {
				return "", fmt.Errorf("trailing backslash")
			}
			b.WriteString(regexp.QuoteMeta(string(g[i+1])))
			i += 2
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
			i++
		}
	}
	return b.String(), nil
}
