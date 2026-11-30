// Package packing selects section variants under a token budget. It is
// deterministic and never cuts a declaration: a section is either included in
// one of its complete variants or omitted, and omissions are reported.
package packing

import (
	"sort"

	"github.com/raul-alberto/ctx-slim/internal/extraction"
)

// Dropped describes a section that did not fit.
type Dropped struct {
	File     string
	Title    string
	Priority int
	Tokens   int // cost of its leanest variant
}

// Result is the outcome of Select.
type Result struct {
	Blocks  []extraction.Block
	Dropped []Dropped
	Used    int // estimated tokens of the chosen blocks
}

// Select chooses variants so that the summed cost stays within budget.
//
// Pass 1 walks sections by priority and reserves the leanest variant of each
// that fits, so every high-value declaration is represented before anything
// is enriched. Pass 2 then upgrades sections (again by priority) to richer
// variants while budget remains.
func Select(sections []extraction.Section, budget int) Result {
	order := make([]int, len(sections))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := sections[order[a]], sections[order[b]]
		switch {
		case x.Priority != y.Priority:
			return x.Priority > y.Priority
		case x.FileRank != y.FileRank:
			return x.FileRank < y.FileRank
		case x.Line != y.Line:
			return x.Line < y.Line
		}
		return x.ID < y.ID
	})
	chosen := make([]int, len(sections))
	for i := range chosen {
		chosen[i] = -1
	}
	remaining := budget
	var res Result
	for _, i := range order {
		s := sections[i]
		lean := len(s.Variants) - 1
		if c := s.Variants[lean].Tokens; c <= remaining {
			chosen[i] = lean
			remaining -= c
		} else {
			res.Dropped = append(res.Dropped, Dropped{File: s.File, Title: s.Title, Priority: s.Priority, Tokens: c})
		}
	}
	for _, i := range order {
		if chosen[i] < 0 {
			continue
		}
		s := sections[i]
		for v := 0; v < chosen[i]; v++ { // richest first
			delta := s.Variants[v].Tokens - s.Variants[chosen[i]].Tokens
			if delta <= remaining {
				remaining -= delta
				chosen[i] = v
				break
			}
		}
	}
	for i, s := range sections {
		if chosen[i] < 0 {
			continue
		}
		v := s.Variants[chosen[i]]
		res.Used += v.Tokens
		res.Blocks = append(res.Blocks, extraction.Block{
			Category: v.Category, Level: v.Level, File: s.File, Title: v.Title, Text: v.Text,
			Line: s.Line, FileRank: s.FileRank, Priority: s.Priority,
		})
	}
	sort.SliceStable(res.Blocks, func(a, b int) bool {
		x, y := res.Blocks[a], res.Blocks[b]
		switch {
		case x.Category != y.Category:
			return x.Category < y.Category
		case x.FileRank != y.FileRank:
			return x.FileRank < y.FileRank
		}
		return x.Line < y.Line
	})
	return res
}
