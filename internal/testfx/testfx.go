// Package testfx builds indexes of fixture projects for higher level tests.
package testfx

import (
	"context"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/discovery"
	"github.com/raul-alberto/ctx-slim/internal/index"
	"github.com/raul-alberto/ctx-slim/internal/language"
	"github.com/raul-alberto/ctx-slim/internal/language/golang"
)

// Index scans and indexes the project at root.
func Index(t testing.TB, root string) *index.Index {
	t.Helper()
	scan, err := discovery.Scan(context.Background(), discovery.Options{Root: root, MaxFileSize: 1 << 20, MaxFiles: 10000, MaxDepth: 30})
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Build(context.Background(), scan, language.NewRegistry(golang.New()), index.Options{MaxFileSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// Paths lists the indexed paths.
func Paths(ix *index.Index) []string {
	var out []string
	for _, e := range ix.Entries {
		out = append(out, e.File.Path)
	}
	return out
}
