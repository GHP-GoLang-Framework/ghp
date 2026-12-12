package pages

import (
	"go/parser"
	"go/token"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestGenRoutesIsValidGo parses the generated file with the real Go parser
// so a regression in the import block (duplicate path, bad quoting, a
// missing net/http) fails here instead of at a later `go build`.
func TestGenRoutesIsValidGo(t *testing.T) {
	files := []*Page{
		{RelDir: "", FileName: "index", FuncName: "Index", PkgName: "main", Route: "/"},
		{RelDir: "blog", FileName: "index", FuncName: "Index", PkgName: "blog", Route: "/blog"},
		{RelDir: "blog", FileName: "[slug]", FuncName: "Slug", PkgName: "blog", Route: "/blog/{slug}"},
		{RelDir: "docs", FileName: "guide", FuncName: "Guide", PkgName: "docs", Route: "/docs/guide"},
		{RelDir: "docs/api", FileName: "v1", FuncName: "V1", PkgName: "api", Route: "/docs/api/v1"},
	}

	got := GenRoutes(files, "example.com/site")

	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "ghproutes.go", got, 0); err != nil {
		t.Fatalf("GenRoutes produced invalid Go: %v\n---\n%s", err, got)
	}
}

// TestGenRoutesOnlyMainHasNoSubdirImports pins the minimal case: a site
// whose pages all live in the main package imports net/http and nothing
// else, in the one-line form.
func TestGenRoutesOnlyMainHasNoSubdirImports(t *testing.T) {
	files := []*Page{
		{RelDir: "", FileName: "index", FuncName: "Index", PkgName: "main", Route: "/"},
		{RelDir: "", FileName: "about", FuncName: "About", PkgName: "main", Route: "/about"},
	}

	got := GenRoutes(files, "example.com/site")

	if !strings.Contains(got, `import "net/http"`) {
		t.Errorf("expected the one-line net/http import:\n%s", got)
	}
	if strings.Contains(got, "import (") {
		t.Errorf("no subdirectory page should mean no import block:\n%s", got)
	}
}

// TestGenRoutesDedupesSharedSubdirImport checks two pages in the same
// subdirectory yield a single import line for it - a duplicate would not
// compile.
func TestGenRoutesDedupesSharedSubdirImport(t *testing.T) {
	files := []*Page{
		{RelDir: "blog", FileName: "index", FuncName: "Index", PkgName: "blog", Route: "/blog"},
		{RelDir: "blog", FileName: "about", FuncName: "About", PkgName: "blog", Route: "/blog/about"},
	}

	got := GenRoutes(files, "example.com/site")

	if n := strings.Count(got, `"example.com/site/blog"`); n != 1 {
		t.Errorf("blog import appears %d times, want 1:\n%s", n, got)
	}
}

// TestGenRoutesEmptySiteStillImportsHTTP guards the degenerate case: no
// pages at all must still produce a file that compiles, which requires
// net/http for the ServeMux signatures.
func TestGenRoutesEmptySiteStillImportsHTTP(t *testing.T) {
	got := GenRoutes(nil, "example.com/site")

	if !strings.Contains(got, `import "net/http"`) {
		t.Errorf("empty site must still import net/http:\n%s", got)
	}

	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "ghproutes.go", got, 0); err != nil {
		t.Fatalf("empty-site routes are not valid Go: %v\n---\n%s", err, got)
	}
}

// TestGenRoutesMethods covers the contract of <go:methods>: one route per
// declared method, no automatic GET, and GET for a page with no declaration.
func TestGenRoutesMethods(t *testing.T) {
	files := []*Page{
		{RelDir: "", FileName: "index", FuncName: "Index", PkgName: "main", Route: "/", Methods: []string{"GET"}},
		{RelDir: "", FileName: "api", FuncName: "Api", PkgName: "main", Route: "/api", Methods: []string{"POST", "GET"}},
		{RelDir: "", FileName: "only", FuncName: "Only", PkgName: "main", Route: "/only", Methods: []string{"POST"}},
		{RelDir: "", FileName: "verbs", FuncName: "Verbs", PkgName: "main", Route: "/verbs", Methods: []string{"PUT", "PATCH", "DELETE"}},
		{RelDir: "", FileName: "default", FuncName: "Default", PkgName: "main", Route: "/default"},
	}

	got := GenRoutes(files, "example.com/site")

	for _, want := range []string{
		`mux.HandleFunc("GET /", Index)`,
		`mux.HandleFunc("GET /api", Api)`,
		`mux.HandleFunc("POST /api", Api)`,
		`mux.HandleFunc("POST /only", Only)`,
		`mux.HandleFunc("DELETE /verbs", Verbs)`,
		`mux.HandleFunc("PATCH /verbs", Verbs)`,
		`mux.HandleFunc("PUT /verbs", Verbs)`,
		`mux.HandleFunc("GET /default", Default)`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `mux.HandleFunc("GET /only"`) || strings.Contains(got, `mux.HandleFunc("GET /verbs"`) {
		t.Errorf("GET was added automatically to a declared method set:\n%s", got)
	}

	wantPatterns := []string{
		"DELETE /verbs", "GET /", "GET /api", "GET /default",
		"POST /api", "POST /only", "PATCH /verbs", "PUT /verbs",
	}
	sort.Strings(wantPatterns)
	found := regexp.MustCompile(`mux\.HandleFunc\("([^"]+)"`).FindAllStringSubmatch(got, -1)
	gotPatterns := make([]string, 0, len(found))
	for _, m := range found {
		gotPatterns = append(gotPatterns, m[1])
	}
	if !reflect.DeepEqual(gotPatterns, wantPatterns) {
		t.Errorf("patterns = %#v, want %#v:\n%s", gotPatterns, wantPatterns, got)
	}

	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "ghproutes.go", got, 0); err != nil {
		t.Fatalf("GenRoutes produced invalid Go: %v\n---\n%s", err, got)
	}
}

// TestGenRoutesAllSubsets verifies all 31 possible method sets produce
// exactly the matching mux patterns - no method dropped, none added - and
// that the output is byte-for-byte the same on repeated generation.
func TestGenRoutesAllSubsets(t *testing.T) {
	all := []string{"GET", "POST", "PUT", "PATCH", "DELETE"}
	re := regexp.MustCompile(`mux\.HandleFunc\("([^"]+)", Index\)`)

	for mask := 1; mask < 1<<len(all); mask++ {
		var methods []string
		for i, name := range all {
			if mask&(1<<i) != 0 {
				methods = append(methods, name)
			}
		}

		page := &Page{RelDir: "", FileName: "index", FuncName: "Index", PkgName: "main", Route: "/", Methods: methods}
		got := GenRoutes([]*Page{page}, "example.com/site")

		found := re.FindAllStringSubmatch(got, -1)
		var patterns []string
		for _, m := range found {
			patterns = append(patterns, m[1])
		}
		want := make([]string, 0, len(methods))
		for _, method := range methods {
			want = append(want, method+" /")
		}
		sort.Strings(want)
		if !reflect.DeepEqual(patterns, want) {
			t.Errorf("methods %#v produced patterns %#v, want %#v", methods, patterns, want)
		}
		if again := GenRoutes([]*Page{page}, "example.com/site"); again != got {
			t.Errorf("methods %#v produced unstable output", methods)
		}
	}
}

func TestGenRoutesTopLevel(t *testing.T) {
	files := []*Page{
		{RelDir: "", FileName: "about", FuncName: "About", PkgName: "main", Route: "/about"},
	}
	got := GenRoutes(files, "example.com/site")

	for _, want := range []string{
		"package main",
		`import "net/http"`,
		"mux.HandleFunc(\"GET /about\", About)",
		"func NewServer() *http.ServeMux",
		"func AddRoutes(mux *http.ServeMux)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
}

func TestGenRoutesSubdirSortsAndImports(t *testing.T) {
	files := []*Page{
		{RelDir: "blog", FileName: "[slug]", FuncName: "Slug", PkgName: "blog", Route: "/blog/{slug}"},
		{RelDir: "", FileName: "index", FuncName: "Index", PkgName: "main", Route: "/"},
		{RelDir: "blog", FileName: "index", FuncName: "Index", PkgName: "blog", Route: "/blog"},
		{RelDir: "docs", FileName: "guide", FuncName: "Guide", PkgName: "docs", Route: "/docs/guide"},
	}
	got := GenRoutes(files, "example.com/site")

	for _, want := range []string{
		`import (`,
		`"example.com/site/blog"`,
		`"example.com/site/docs"`,
		"mux.HandleFunc(\"GET /\", Index)",
		"mux.HandleFunc(\"GET /blog\", blog.Index)",
		"mux.HandleFunc(\"GET /blog/{slug}\", blog.Slug)",
		"mux.HandleFunc(\"GET /docs/guide\", docs.Guide)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}

	// Routes must be emitted sorted by pattern.
	routes := []string{"GET /", "GET /blog", "GET /blog/{slug}", "GET /docs/guide"}
	pos := make([]int, len(routes))
	for i, r := range routes {
		idx := strings.Index(got, r)
		if idx < 0 {
			t.Fatalf("route %q not found", r)
		}
		pos[i] = idx
	}
	for i := 1; i < len(pos); i++ {
		if pos[i] < pos[i-1] {
			t.Errorf("routes out of order: %v", routes)
		}
	}
}

// TestGenRoutesAliasesCollidingPackageNames guards a real build failure:
// "admin/posts" and "posts" both declare package posts, so importing both
// without aliases redeclares the package name in ghproutes.go.
func TestGenRoutesAliasesCollidingPackageNames(t *testing.T) {
	files := []*Page{
		{RelDir: "", FileName: "index", FuncName: "Index", PkgName: "main", Route: "/"},
		{RelDir: "posts", FileName: "index", FuncName: "Index", PkgName: "posts", Route: "/posts", Methods: []string{"GET"}},
		{RelDir: "admin/posts", FileName: "index", FuncName: "Index", PkgName: "posts", Route: "/admin/posts", Methods: []string{"GET", "POST"}},
	}

	got := GenRoutes(files, "example.com/site")

	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "ghproutes.go", got, 0); err != nil {
		t.Fatalf("GenRoutes produced invalid Go: %v\n---\n%s", err, got)
	}
	for _, want := range []string{
		`posts "example.com/site/posts"`,
		`adminposts "example.com/site/admin/posts"`,
		`mux.HandleFunc("GET /posts", posts.Index)`,
		`mux.HandleFunc("POST /admin/posts", adminposts.Index)`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, `"example.com/site/posts"`) != 1 {
		t.Errorf("expected one plain posts import:\n%s", got)
	}
}
