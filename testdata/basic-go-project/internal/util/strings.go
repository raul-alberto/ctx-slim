package util

import "strings"

// Slugify lower-cases and hyphenates s.
func Slugify(s string) string { return strings.ReplaceAll(strings.ToLower(s), " ", "-") }
