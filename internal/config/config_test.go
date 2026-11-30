package config

import "testing"

func TestDefaultsAreValid(t *testing.T) {
	o := Default()
	o.Task = "x"
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	if o.Mode != ModeBalanced || o.Budget != 8000 || o.Format != FormatMarkdown {
		t.Errorf("%+v", o)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	for name, mod := range map[string]func(*Options){
		"budget":  func(o *Options) { o.Budget = MinBudget - 1 },
		"context": func(o *Options) { o.ContextLines = 201 },
		"depth":   func(o *Options) { o.Depth = 6 },
		"top":     func(o *Options) { o.TopFiles = 51 },
		"size":    func(o *Options) { o.MaxFileSize = 10 },
		"files":   func(o *Options) { o.MaxFiles = 0 },
		"both":    func(o *Options) { o.Task, o.TaskFile = "a", "b" },
	} {
		o := Default()
		mod(&o)
		if o.Validate() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParsers(t *testing.T) {
	if m, err := ParseMode("FULL"); err != nil || m != ModeFull {
		t.Error("mode is case-insensitive")
	}
	if _, err := ParseMode("x"); err == nil {
		t.Error("bad mode")
	}
	if f, err := ParseFormat("md"); err != nil || f != FormatMarkdown {
		t.Error("md alias")
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Error("bad format")
	}
}
