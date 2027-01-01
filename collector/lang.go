package main

import (
	"path"
	"regexp"
	"strings"
)

type fileType struct {
	name, kind string
}

// Match exact filenames first (go.mod), then the longest compound suffix
// (.blade.php before .php). Keep original case when Linguist distinguishes it.
func identify(p string) fileType {
	base := path.Base(p)
	if ft, ok := byFilename[base]; ok {
		return ft
	}
	// Linguist's filename table omits common extensionless prose.
	switch strings.ToUpper(base) {
	case "README", "CHANGELOG", "CONTRIBUTING", "AUTHORS", "LICENSE", "COPYING":
		return fileType{"Text", "prose"}
	}
	for i, ch := range base {
		if ch != '.' {
			continue
		}
		suffix := base[i:]
		if ft, ok := byExtension[suffix]; ok {
			return ft
		}
		if ft, ok := byExtension[strings.ToLower(suffix)]; ok {
			return ft
		}
	}
	return fileType{}
}

type purpose int

const (
	source purpose = iota
	tests
	docs
	config
	purposeCount
)

type breakdown [purposeCount]int

var testFile = regexp.MustCompile(`(^test_|[._](test|spec)\.|Test(s)?\.|Spec\.)`)

// Classify the whole file once. Fixture data under tests belongs to tests,
// and examples embedded in a docs tree belong to documentation.
func (ft fileType) purpose(p string) purpose {
	dir, base := path.Split(p)
	dir = "/" + strings.ToLower(dir)
	in := func(names ...string) bool {
		for _, name := range names {
			if strings.Contains(dir, "/"+name+"/") {
				return true
			}
		}
		return false
	}
	switch {
	case in("test", "tests", "__tests__", "testdata", "spec", "specs") || testFile.MatchString(base):
		return tests
	case ft.kind == "prose" || ft.name == "MDX" || in("doc", "docs", "documentation"):
		return docs
	case in(".github", "infra", "infrastructure", "deploy", "terraform", "k8s"):
		return config
	}
	switch ft.name {
	case "Makefile", "Dockerfile", "CMake", "HCL", "Nix", "Starlark", "Gradle", "Just":
		return config
	case "SQL", "Protocol Buffer", "GraphQL", "SVG":
		return source
	}
	if ft.kind == "data" {
		return config
	}
	return source
}

// Files that churn without anyone writing them: lockfiles, vendored and
// generated code. They're left out of both daily diffs and LOC totals.
var (
	skipNames = map[string]bool{
		"go.work.sum":           true,
		"bun.lockb":             true,
		"go.sum":                true,
		"package-lock.json":     true,
		"pnpm-lock.yaml":        true,
		"npm-shrinkwrap.json":   true,
		"Package.resolved":      true,
		"requirements.lock.txt": true,
	}
	skipDirs     = []string{"vendor/", "node_modules/", "third_party/", "dist/"}
	skipSuffixes = []string{".lock", ".pb.go", "_gen.go", ".gen.go", ".min.js", ".min.css"}
)

func excluded(p string) bool {
	if skipNames[path.Base(p)] {
		return true
	}
	for _, d := range skipDirs {
		if strings.HasPrefix(p, d) || strings.Contains(p, "/"+d) {
			return true
		}
	}
	for _, s := range skipSuffixes {
		if strings.HasSuffix(p, s) {
			return true
		}
	}
	return false
}

// Go generators such as sqlc also produce ordinary names like db.go.
// Match the standard generated-code comment only before the package clause.
var goHeader = regexp.MustCompile(`(?m)^(// Code generated .* DO NOT EDIT\.\r?$|package[ \t])`)

func generatedGo(data []byte) bool {
	m := goHeader.Find(data)
	return len(m) > 0 && m[0] == '/'
}
