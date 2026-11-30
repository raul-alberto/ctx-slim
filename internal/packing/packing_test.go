package packing

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/raul-alberto/ctx-slim/internal/extraction"
)

func sec(id string, prio int, costs ...int) extraction.Section {
	s := extraction.Section{ID: id, File: id + ".go", Title: id, Priority: prio, Line: 1}
	for i, c := range costs {
		lvl := "full"
		if i == len(costs)-1 {
			lvl = "signature"
		}
		s.Variants = append(s.Variants, extraction.Variant{Category: extraction.CatSource, Level: lvl, Text: fmt.Sprintf("%s-v%d", id, i), Tokens: c})
	}
	return s
}

func used(r Result) int {
	n := 0
	for _, b := range r.Blocks {
		var tok int
		fmt.Sscanf(b.Text[len(b.Title)+2:], "%d", &tok)
		n += tok
	}
	return n
}

func TestBudgetIsNeverExceeded(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 200; iter++ {
		var secs []extraction.Section
		for i := 0; i < 30; i++ {
			lean := 5 + rng.Intn(40)
			secs = append(secs, sec(fmt.Sprint("s", i), rng.Intn(9000), lean+rng.Intn(200), lean))
		}
		budget := rng.Intn(600)
		r := Select(secs, budget)
		if r.Used > budget {
			t.Fatalf("iter %d: used %d > budget %d", iter, r.Used, budget)
		}
		if len(r.Blocks)+len(r.Dropped) != len(secs) {
			t.Fatalf("every section must be included or reported as dropped")
		}
	}
}

func TestHighPriorityBeatsLowPriority(t *testing.T) {
	secs := []extraction.Section{sec("low", 1000, 50), sec("high", 9000, 50), sec("mid", 5000, 50)}
	r := Select(secs, 100)
	if len(r.Blocks) != 2 || len(r.Dropped) != 1 || r.Dropped[0].Title != "low" {
		t.Errorf("blocks=%d dropped=%+v", len(r.Blocks), r.Dropped)
	}
	// a lower-priority section is omitted instead of cutting a high-priority one
	r = Select([]extraction.Section{sec("big-high", 9000, 90), sec("small-low", 1000, 20)}, 100)
	if len(r.Blocks) != 1 || r.Blocks[0].Title != "big-high-v0" && r.Blocks[0].File != "big-high.go" {
		t.Errorf("%+v", r.Blocks)
	}
}

func TestLeanVariantsFirstThenUpgrades(t *testing.T) {
	// two sections: rich variants would not both fit, but both lean ones do.
	secs := []extraction.Section{sec("a", 9000, 300, 20), sec("b", 8000, 300, 20)}
	r := Select(secs, 330)
	if len(r.Blocks) != 2 {
		t.Fatalf("both sections must be represented: %+v", r.Blocks)
	}
	levels := map[string]string{}
	for _, b := range r.Blocks {
		levels[b.File] = b.Level
	}
	if levels["a.go"] != "full" || levels["b.go"] != "signature" {
		t.Errorf("highest priority gets the upgrade: %v", levels)
	}
	if r2 := Select(secs, 1000); r2.Blocks[0].Level != "full" || r2.Blocks[1].Level != "full" {
		t.Error("plenty of budget: everything rich")
	}
}

func TestDeterministicRegardlessOfInputOrder(t *testing.T) {
	var secs []extraction.Section
	for i := 0; i < 40; i++ {
		s := sec(fmt.Sprint("s", i), (i%5)*1000, 80, 10)
		s.FileRank, s.Line = i%4, i
		secs = append(secs, s)
	}
	want := Select(secs, 300)
	rng := rand.New(rand.NewSource(7))
	for k := 0; k < 20; k++ {
		shuffled := append([]extraction.Section(nil), secs...)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		got := Select(shuffled, 300)
		if !reflect.DeepEqual(want.Blocks, got.Blocks) || !reflect.DeepEqual(want.Dropped, got.Dropped) {
			t.Fatal("selection depends on input order")
		}
	}
}

func TestEmptyAndZeroBudget(t *testing.T) {
	if r := Select(nil, 100); len(r.Blocks) != 0 || len(r.Dropped) != 0 || r.Used != 0 {
		t.Error("empty input")
	}
	r := Select([]extraction.Section{sec("a", 1, 10)}, 0)
	if len(r.Blocks) != 0 || len(r.Dropped) != 1 {
		t.Errorf("%+v", r)
	}
}

func TestBlocksAreOrderedForRendering(t *testing.T) {
	a := sec("a", 5000, 10)
	a.Variants[0].Category = extraction.CatTests
	b := sec("b", 1000, 10)
	b.Variants[0].Category = extraction.CatSymbols
	c := sec("c", 3000, 10)
	c.Variants[0].Category = extraction.CatRoutes
	r := Select([]extraction.Section{a, b, c}, 100)
	got := []extraction.Category{r.Blocks[0].Category, r.Blocks[1].Category, r.Blocks[2].Category}
	if !reflect.DeepEqual(got, []extraction.Category{extraction.CatRoutes, extraction.CatSymbols, extraction.CatTests}) {
		t.Errorf("%v", got)
	}
}
