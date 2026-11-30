package security

import (
	"strings"
	"testing"
)

func TestIsSensitivePath(t *testing.T) {
	sensitive := []string{".env", ".env.local", ".env.production", "cfg/.env", "prod.env", "id_rsa", "home/.ssh/id_ed25519",
		"credentials", "credentials.json", "secrets.yaml", "server.pem", "tls/private.key", "store.p12", "cert.pfx",
		".npmrc", "terraform.tfstate", "prod.tfvars"}
	for _, p := range sensitive {
		if ok, _ := IsSensitivePath(p); !ok {
			t.Errorf("%q should be sensitive", p)
		}
	}
	safe := []string{".env.example", ".env.sample", "config/.env.template", "internal/secrets/secrets.go", "credentials.go",
		"id_rsa.pub", "main.go", "README.md", "keys.go", "environment.go", "secret_test.go"}
	for _, p := range safe {
		if ok, why := IsSensitivePath(p); ok {
			t.Errorf("%q should not be sensitive (%s)", p, why)
		}
	}
}

func fake(parts ...string) string { return strings.Join(parts, "") }

func TestRedactTokensAndKeys(t *testing.T) {
	aws := fake("AKIA", "IOSFODNN7EXAMPLE")
	gh := fake("ghp_", strings.Repeat("aB3dE5", 6))
	slack := fake("xoxb-", "123456789012-abcdefghijkl")
	key := fake("-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAfakefakefake\nline2fake\n-----END RSA PRIVATE KEY-----")
	jwt := fake("eyJhbGciOiJIUzI1NiJ9", ".", "eyJzdWIiOiIxMjM0NTY3ODkwIn0", ".", "abcdefghij1234567890")
	src := "package x\n// aws " + aws + "\nvar gh = \"" + gh + "\"\n" + slack + "\n" + key + "\nvar j = \"" + jwt + "\"\nfunc ok() {}\n"
	out, fs := Redact("x.go", src)
	for _, secret := range []string{aws, gh, slack, "MIIEowIBAAKCAQEAfakefakefake", "line2fake", jwt} {
		if strings.Contains(out, secret) {
			t.Errorf("secret %q leaked", secret[:6])
		}
	}
	if len(fs) < 5 {
		t.Errorf("expected at least 5 findings, got %d", len(fs))
	}
	if strings.Count(out, "\n") != strings.Count(src, "\n") {
		t.Error("line count must be preserved so line numbers stay valid")
	}
	if !strings.Contains(out, "func ok() {}") || !strings.Contains(out, Placeholder) {
		t.Error("code must be kept and placeholder present")
	}
	for _, f := range fs {
		if strings.Contains(f.Rule, "AKIA") {
			t.Error("findings must not carry values")
		}
	}
}

func TestRedactAssignments(t *testing.T) {
	cases := []struct {
		name, in string
		redact   bool
	}{
		{"x.go", `password := "Sup3rS3cret!"`, true},
		{"x.go", `Config{APIKey: "k9x8c7v6b5n4"}`, true},
		{"x.json", `{"client_secret": "abcDEF123456"}`, true},
		{"x.go", `dsn := "postgres://admin:hunter2pass@db:5432/app"`, true},
		{"x.go", `req.Header.Set("Authorization", "x"); h = "Authorization: Bearer abcdefghijklmnop12345"`, true},
		{".env.example", "API_TOKEN=abcd1234efgh5678\n", true},
		{"settings.yaml", "db_password: s3cr3tValue99\n", true},
		// must NOT be redacted:
		{"x.go", `password := os.Getenv("PASSWORD")`, false},
		{"x.go", `msg := "invalid password format"`, false},
		{"x.go", `token := "your-token-here"`, false},
		{"x.go", `secret = "changeme"`, false},
		{"x.go", `if token == "abc12345" {}`, false},
		{"x.go", `passwordField = "password"`, false},
		{"x.go", `url := "https://example.com/path"`, false},
		{"x.yaml", "password: ${DB_PASSWORD}\n", false},
		{"x.go", `tokens := make([]string, 0)`, false},
		{".env.example", "API_TOKEN=<your token>\n", false},
	}
	for _, c := range cases {
		out, fs := Redact(c.name, c.in)
		if c.redact && (len(fs) == 0 || !strings.Contains(out, Placeholder)) {
			t.Errorf("%s: %q should be redacted, got %q", c.name, c.in, out)
		}
		if !c.redact && (len(fs) != 0 || out != c.in) {
			t.Errorf("%s: %q should be untouched, got %q", c.name, c.in, out)
		}
	}
}

func TestRedactIsIdempotentAndHandlesUnterminatedKey(t *testing.T) {
	in := "x := \"-----BEGIN PRIVATE KEY-----\nabcdef\n"
	once, _ := Redact("a.go", in)
	twice, fs := Redact("a.go", once)
	if once != twice || len(fs) != 0 {
		t.Error("redaction must be idempotent")
	}
	if strings.Contains(once, "abcdef") {
		t.Error("unterminated private key block must be redacted to the end")
	}
}

func TestRedactEmpty(t *testing.T) {
	if out, fs := Redact("a", ""); out != "" || fs != nil {
		t.Error("empty input")
	}
}
