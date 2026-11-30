package tokenizer

import (
	"strings"
	"testing"
	"time"
)

func TestEmptyAndName(t *testing.T) {
	var h Heuristic
	if h.Estimate("") != 0 {
		t.Error("empty text must be 0 tokens")
	}
	if h.Name() != "heuristic-v1" {
		t.Error(h.Name())
	}
	st := Measure(h, "")
	if st.Bytes != 0 || st.Lines != 0 || st.Words != 0 || st.Chars != 0 {
		t.Errorf("%+v", st)
	}
}

func TestMeasureExactCounts(t *testing.T) {
	st := Measure(Heuristic{}, "olá mundo\nsegunda linha")
	if st.Bytes != 24 || st.Chars != 23 || st.Words != 4 || st.Lines != 2 {
		t.Errorf("%+v", st)
	}
	if st.Estimator != "heuristic-v1" || st.Tokens <= 0 {
		t.Errorf("%+v", st)
	}
	if Measure(Heuristic{}, "a\n").Lines != 1 {
		t.Error("trailing newline must not add a line")
	}
}

func TestRepresentativeTexts(t *testing.T) {
	var h Heuristic
	cases := []struct {
		name     string
		text     string
		min, max int
	}{
		{"english", "The login endpoint returns an error when the user submits valid credentials.", 12, 30},
		{"portuguese", "O ponto de acesso de autenticação devolve um erro quando as credenciais são válidas.", 14, 36},
		{"code", "func (s *Service) Login(ctx context.Context, email string) (*Session, error) {\n\treturn nil, err\n}", 25, 60},
		{"markdown", "## Title\n\n- item one\n- item two\n\n```go\nx := 1\n```\n", 12, 40},
		{"cjk", "你好世界", 4, 8},
		{"digits", "1234567890", 3, 5},
		{"emoji", "🚀", 1, 3},
	}
	for _, c := range cases {
		if n := h.Estimate(c.text); n < c.min || n > c.max {
			t.Errorf("%s: %d tokens outside [%d,%d]", c.name, n, c.min, c.max)
		}
	}
}

func TestInvalidUTF8DoesNotPanic(t *testing.T) {
	if n := (Heuristic{}).Estimate("ok \xff\xfe bad \xc3"); n <= 0 {
		t.Error("expected positive estimate")
	}
}

func TestMonotonicAndDeterministic(t *testing.T) {
	var h Heuristic
	text := "func main() { fmt.Println(\"hello\") }\n"
	a := h.Estimate(text)
	if a != h.Estimate(text) {
		t.Error("estimates must be deterministic")
	}
	if h.Estimate(text+text) < a || h.Estimate(text+text) > 2*a+1 {
		t.Error("doubling the text should roughly double the estimate")
	}
}

func TestLargeInputIsFast(t *testing.T) {
	text := strings.Repeat("func handle(w http.ResponseWriter, r *http.Request) { return }\n", 200000) // ~12 MB
	start := time.Now()
	n := (Heuristic{}).Estimate(text)
	if n < 1_000_000 {
		t.Errorf("suspiciously low estimate %d", n)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("too slow: %v", d)
	}
}
