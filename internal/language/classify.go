package language

import (
	"path"
	"strings"
)

// FileKind is the coarse role of a file in a repository.
type FileKind string

// File kinds. Only source, doc, config and unknown files are analysed.
const (
	FileSource    FileKind = "source"
	FileDoc       FileKind = "doc"
	FileConfig    FileKind = "config"
	FileData      FileKind = "data"
	FileBinary    FileKind = "binary"
	FileGenerated FileKind = "generated"
	FileUnknown   FileKind = "unknown"
)

// Class is the classification of one path.
type Class struct {
	Language string
	Kind     FileKind
}

// Indexable reports whether files of this kind are read and analysed.
func (c Class) Indexable() bool {
	switch c.Kind {
	case FileSource, FileDoc, FileConfig, FileUnknown:
		return true
	}
	return false
}

// group declares a family of extensions sharing a language and kind. Adding a
// language means adding a group, not editing scattered switch statements.
type group struct {
	language string
	kind     FileKind
	exts     []string
}

var groups = []group{
	{"Go", FileSource, []string{".go"}},
	{"Python", FileSource, []string{".py", ".pyi"}},
	{"JavaScript", FileSource, []string{".js", ".mjs", ".cjs", ".jsx"}},
	{"TypeScript", FileSource, []string{".ts", ".tsx", ".mts", ".cts"}},
	{"Rust", FileSource, []string{".rs"}},
	{"Java", FileSource, []string{".java"}},
	{"Kotlin", FileSource, []string{".kt", ".kts"}},
	{"C", FileSource, []string{".c", ".h"}},
	{"C++", FileSource, []string{".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx"}},
	{"C#", FileSource, []string{".cs"}},
	{"Ruby", FileSource, []string{".rb"}},
	{"PHP", FileSource, []string{".php"}},
	{"Swift", FileSource, []string{".swift"}},
	{"Scala", FileSource, []string{".scala"}},
	{"Shell", FileSource, []string{".sh", ".bash", ".zsh"}},
	{"PowerShell", FileSource, []string{".ps1", ".psm1"}},
	{"SQL", FileSource, []string{".sql"}},
	{"Lua", FileSource, []string{".lua"}},
	{"Dart", FileSource, []string{".dart"}},
	{"Elixir", FileSource, []string{".ex", ".exs"}},
	{"Haskell", FileSource, []string{".hs"}},
	{"Vue", FileSource, []string{".vue"}},
	{"Svelte", FileSource, []string{".svelte"}},
	{"HTML", FileSource, []string{".html", ".htm"}},
	{"CSS", FileSource, []string{".css", ".scss", ".sass", ".less"}},
	{"Protobuf", FileSource, []string{".proto"}},
	{"Terraform", FileSource, []string{".tf"}},
	{"Markdown", FileDoc, []string{".md", ".mdx", ".markdown"}},
	{"Text", FileDoc, []string{".txt", ".rst", ".adoc"}},
	{"YAML", FileConfig, []string{".yaml", ".yml"}},
	{"TOML", FileConfig, []string{".toml"}},
	{"JSON", FileConfig, []string{".json", ".jsonc"}},
	{"INI", FileConfig, []string{".ini", ".cfg", ".conf", ".properties"}},
	{"XML", FileConfig, []string{".xml"}},
	{"Data", FileData, []string{".csv", ".tsv", ".ndjson", ".jsonl", ".log", ".parquet"}},
	{"Binary", FileBinary, []string{
		// images
		".png", ".jpg", ".jpeg", ".gif", ".bmp", ".ico", ".webp", ".tiff", ".psd", ".svg",
		// audio / video
		".mp3", ".wav", ".flac", ".ogg", ".mp4", ".mkv", ".mov", ".avi", ".webm",
		// archives
		".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".jar", ".war", ".whl",
		// executables, objects, bytecode
		".exe", ".dll", ".so", ".dylib", ".a", ".o", ".obj", ".class", ".pyc", ".pyo", ".wasm", ".bin", ".iso",
		// fonts
		".ttf", ".otf", ".woff", ".woff2", ".eot",
		// office / databases
		".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".db", ".sqlite", ".sqlite3",
		// temporary / editor files
		".tmp", ".swp", ".swo", ".bak",
	}},
}

var byExt = func() map[string]Class {
	m := map[string]Class{}
	for _, g := range groups {
		for _, e := range g.exts {
			m[e] = Class{Language: g.language, Kind: g.kind}
		}
	}
	return m
}()

var byName = map[string]Class{
	"dockerfile":        {"Dockerfile", FileConfig},
	"makefile":          {"Make", FileConfig},
	"go.mod":            {"Go module", FileConfig},
	"go.work":           {"Go module", FileConfig},
	"cmakelists.txt":    {"CMake", FileConfig},
	"gemfile":           {"Ruby", FileConfig},
	"license":           {"Text", FileDoc},
	"readme":            {"Text", FileDoc},
	"go.sum":            {"Lockfile", FileGenerated},
	"package-lock.json": {"Lockfile", FileGenerated}, "yarn.lock": {"Lockfile", FileGenerated},
	"pnpm-lock.yaml": {"Lockfile", FileGenerated}, "cargo.lock": {"Lockfile", FileGenerated},
	"poetry.lock": {"Lockfile", FileGenerated}, "composer.lock": {"Lockfile", FileGenerated},
	"gemfile.lock": {"Lockfile", FileGenerated},
}

var generatedSuffixes = []string{
	".pb.go", ".pb.gw.go", "_generated.go", ".gen.go", "_gen.go", ".min.js", ".min.css", ".map",
	"_string.go", ".g.dart", ".lock",
}

// Classify determines language and kind of a path from its name only.
func Classify(rel string) Class {
	base := strings.ToLower(path.Base(rel))
	if c, ok := byName[base]; ok {
		return c
	}
	if strings.HasSuffix(base, "~") {
		return Class{"Binary", FileBinary}
	}
	for _, s := range generatedSuffixes {
		if strings.HasSuffix(base, s) {
			return Class{Language: languageOf(base), Kind: FileGenerated}
		}
	}
	if strings.HasPrefix(base, "zz_generated") {
		return Class{Language: "Go", Kind: FileGenerated}
	}
	if strings.HasPrefix(base, ".env") { // templates only; real env files are filtered by security
		return Class{"Env", FileConfig}
	}
	if c, ok := byExt[path.Ext(base)]; ok {
		return c
	}
	return Class{Language: "Text", Kind: FileUnknown}
}

func languageOf(base string) string {
	if c, ok := byExt[path.Ext(base)]; ok {
		return c.Language
	}
	return "Generated"
}
