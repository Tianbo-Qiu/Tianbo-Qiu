package main

import "testing"

func TestLinguistLookup(t *testing.T) {
	for _, tc := range []struct {
		path, name string
		want       purpose
	}{
		{"lib/main.zig", "Zig", source},
		{"src/lib.rs", "Rust", source},
		{"src/main.dart", "Dart", source},
		{"server.ex", "Elixir", source},
		{"App.scala", "Scala", source},
		{"include/lib.h", "C", source},
		{"migrations/create.sql", "SQL", source},
		{"views/page.blade.php", "Blade", source},
		{"web/index.tsx", "TypeScript", source},
		{"contest.js", "JavaScript", source},
		{"test_helpers.py", "Python", tests},
		{"pkg/api_test.go", "Go", tests},
		{"testdata/input.json", "JSON", tests},
		{"app.spec.ts", "TypeScript", tests},
		{"pkg/__tests__/index.jsx", "JavaScript", tests},
		{"web/page.test.tsx", "TypeScript", tests},
		{"src/FooTests.java", "Java", tests},
		{"README", "Text", docs},
		{"guide.MD", "Markdown", docs},
		{"docs/examples/snippet.go", "Go", docs},
		{"docs/tests/example.py", "Python", tests},
		{"go.mod", "Go Module", config},
		{"sub/Makefile", "Makefile", config},
		{"CMakeLists.txt", "CMake", config},
		{"Dockerfile", "Dockerfile", config},
		{"deploy/main.tf", "HCL", config},
		{".gitignore", "Ignore List", config},
		{".github/scripts/report.py", "Python", config},
		{"app.yaml", "YAML", config},
		{"requirements.txt", "Pip Requirements", config},
	} {
		ft := identify(tc.path)
		if got := ft.purpose(tc.path); ft.name != tc.name || got != tc.want {
			t.Errorf("%s: got %+v purpose %d, want %s purpose %d", tc.path, ft, got, tc.name, tc.want)
		}
	}
	if identify("unknown.no_such_extension").name != "" {
		t.Error("unknown extension counted")
	}
}

func TestSkipGeneratedAndDependencies(t *testing.T) {
	for _, path := range []string{"pkg/go.sum", "go.work.sum", "nested/Pipfile.lock", "pnpm-lock.yaml", "Package.resolved", "pkg/vendor/lib.zig", "node_modules/lib/index.js", "bundle.min.css", "languages_gen.go"} {
		if !excluded(path) {
			t.Errorf("should exclude %s", path)
		}
	}
}
