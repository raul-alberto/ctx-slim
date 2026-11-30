package security

import (
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Placeholder replaces every detected secret value.
const Placeholder = "[REDACTED: POTENTIAL SECRET]"

// Finding records that a redaction happened. It deliberately holds no value.
type Finding struct {
	Rule string
	Line int
}

type rule struct {
	name   string
	re     *regexp.Regexp
	group  int                 // capture group holding the secret (0 = whole match)
	hints  []string            // lower-case substrings; rule runs only if one is present
	accept func(v string) bool // optional extra check on the secret value
	exts   map[string]bool     // when set, rule applies only to these file kinds
}

var (
	assignKey = `[\w.-]*(?:password|passwd|pwd|secret|api[_-]?key|apikey|access[_-]?key|private[_-]?key|auth[_-]?token|access[_-]?token|token|credential)[\w.-]*`
	rules     = []rule{
		{name: "private-key-block", group: 0, hints: []string{"-----begin"},
			re: regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`)},
		{name: "aws-access-key", group: 0, hints: []string{"akia", "asia"},
			re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
		{name: "github-token", group: 0, hints: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
			re: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{22,})\b`)},
		{name: "gitlab-token", group: 0, hints: []string{"glpat-"},
			re: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
		{name: "slack-token", group: 0, hints: []string{"xox"},
			re: regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`)},
		{name: "google-api-key", group: 0, hints: []string{"aiza"},
			re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
		{name: "stripe-key", group: 0, hints: []string{"sk_", "rk_"},
			re: regexp.MustCompile(`\b[sr]k_(?:live|test)_[0-9A-Za-z]{16,}`)},
		{name: "api-secret-key", group: 0, hints: []string{"sk-"},
			re: regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{24,}`)},
		{name: "npm-token", group: 0, hints: []string{"npm_"},
			re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
		{name: "sendgrid-key", group: 0, hints: []string{"sg."},
			re: regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`)},
		{name: "jwt", group: 0, hints: []string{"eyj"},
			re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
		{name: "authorization-header", group: 2, hints: []string{"authorization"},
			re: regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:bearer|basic|token)\s+)([A-Za-z0-9._~+/=-]{12,})`)},
		{name: "url-credentials", group: 2, hints: []string{"://"},
			re:     regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]{1,20}://[^\s:/@"'<>]+:)([^\s@/"'<>]{3,})@`),
			accept: func(v string) bool { return !strings.ContainsAny(v[:1], "${%<") && !strings.Contains(v, "REDACTED") }},
		{name: "secret-assignment", group: 2,
			hints:  []string{"password", "passwd", "pwd", "secret", "key", "token", "credential"},
			re:     regexp.MustCompile(`(?i)(` + assignKey + `["']?\s*(?::=|=>|=|:)\s*)(?:["'` + "`" + `])([^"'` + "`" + `\r\n]{6,})(?:["'` + "`" + `])`),
			accept: looksLikeSecret},
		{name: "secret-config-value", group: 2,
			hints:  []string{"password", "passwd", "pwd", "secret", "key", "token", "credential"},
			re:     regexp.MustCompile(`(?im)^([ \t]*` + assignKey + `[ \t]*[:=][ \t]*)([^\s"'#` + "`" + `][^\s#]*)`),
			accept: looksLikeSecret,
			exts: map[string]bool{".env": true, ".yaml": true, ".yml": true, ".toml": true,
				".ini": true, ".properties": true, ".conf": true, ".cfg": true, "": true}},
	}
)

// looksLikeSecret filters out placeholders, messages and obvious non-secrets so
// ordinary source code is not destroyed by the assignment rules.
func looksLikeSecret(v string) bool {
	if strings.Contains(v, "REDACTED") || strings.ContainsAny(v, " \t") {
		return false
	}
	if strings.HasPrefix(v, "$") || strings.HasPrefix(v, "{{") || strings.HasPrefix(v, "<") ||
		strings.HasPrefix(v, "%") || strings.HasPrefix(v, "@") || strings.Contains(v, "${") {
		return false
	}
	lv := strings.ToLower(v)
	for _, p := range []string{"example", "changeme", "change-me", "your", "xxxx", "placeholder", "dummy", "sample", "todo", "none", "null", "false", "true", "env:"} {
		if strings.Contains(lv, p) {
			return false
		}
	}
	var lower, upper, digit, symbol int
	for _, r := range v {
		switch {
		case unicode.IsLower(r):
			lower++
		case unicode.IsUpper(r):
			upper++
		case unicode.IsDigit(r):
			digit++
		default:
			symbol++
		}
	}
	if digit > 0 || symbol > 0 || (lower > 0 && upper > 0) {
		return len(v) >= 6
	}
	return len(v) >= 12 // long, purely alphabetic values only
}

// Redact replaces potential secret values in content with Placeholder while
// preserving the number of lines, so line numbers stay valid. name is the file
// path, used to decide which config-style rules apply. Detection is best
// effort and cannot guarantee that every sensitive value is found.
func Redact(name, content string) (string, []Finding) {
	if content == "" {
		return content, nil
	}
	ext := strings.ToLower(path.Ext(name))
	if strings.HasPrefix(strings.ToLower(path.Base(name)), ".env") {
		ext = ".env"
	}
	lower := strings.ToLower(content)
	var findings []Finding
	for i := range rules {
		r := &rules[i]
		if r.exts != nil && !r.exts[ext] {
			continue
		}
		if !hasAny(lower, r.hints) {
			continue
		}
		out, fs := apply(r, content)
		if len(fs) > 0 {
			content = out
			lower = strings.ToLower(content)
			findings = append(findings, fs...)
		}
	}
	return content, findings
}

func hasAny(lower string, hints []string) bool {
	for _, h := range hints {
		if strings.Contains(lower, h) {
			return true
		}
	}
	return false
}

func apply(r *rule, content string) (string, []Finding) {
	matches := r.re.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return content, nil
	}
	var (
		b        strings.Builder
		findings []Finding
		last     int
		line     = 1
		lineAt   int
	)
	for _, m := range matches {
		s, e := m[2*r.group], m[2*r.group+1]
		if s < 0 {
			continue
		}
		val := content[s:e]
		if strings.Contains(val, "[REDACTED") {
			continue
		}
		if r.accept != nil && !r.accept(val) {
			continue
		}
		line += strings.Count(content[lineAt:s], "\n")
		lineAt = s
		b.WriteString(content[last:s])
		b.WriteString(Placeholder)
		b.WriteString(strings.Repeat("\n", strings.Count(val, "\n")))
		last = e
		findings = append(findings, Finding{Rule: r.name, Line: line})
	}
	if len(findings) == 0 {
		return content, nil
	}
	b.WriteString(content[last:])
	return b.String(), findings
}
