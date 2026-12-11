package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ghp/src/internal/pages"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// minProject returns a temp dir with the minimum scaffold a build needs:
// a go.mod declaring the module and a main.go that mounts the generated
// routes. Pages are added by each test.
func minProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "go.mod", "module example.com/site\n\ngo 1.26\n")
	writeFile(t, root, "main.go", `package main

import "net/http"

func main() {
	mux := http.NewServeMux()
	AddRoutes(mux)
}
`)
	return root
}

func TestProjectSuccess(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")
	writeFile(t, src, "blog/index.ghp", "<h1>Blog</h1>\n")

	if err := Project(src, "", ""); err != nil {
		t.Fatalf("Project: %v", err)
	}

	for _, p := range []string{
		filepath.Join(src, "ghproutes.go"),
		filepath.Join(src, "app"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}

	routes, err := os.ReadFile(filepath.Join(src, "ghproutes.go"))
	if err != nil {
		t.Fatalf("read ghproutes.go: %v", err)
	}
	if !strings.Contains(string(routes), `mux.HandleFunc("GET /about", About)`) ||
		!strings.Contains(string(routes), `mux.HandleFunc("GET /blog", blog.Index)`) ||
		!strings.Contains(string(routes), `"example.com/site/blog"`) {
		t.Errorf("unexpected ghproutes.go:\n%s", routes)
	}
}

// TestProjectUsesDeclaredMethods exercises the full build path: the tag is
// read from the .ghp page and ends up in ghproutes.go as one mux pattern per
// method, with no automatic GET for a page that declares POST alone.
func TestProjectUsesDeclaredMethods(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")
	writeFile(t, src, "api.ghp", "<go:methods (GET, POST)/>api\n")
	writeFile(t, src, "submit.ghp", "<go:methods POST/>submit\n")

	if err := Project(src, "", ""); err != nil {
		t.Fatalf("Project: %v", err)
	}

	routes, err := os.ReadFile(filepath.Join(src, "ghproutes.go"))
	if err != nil {
		t.Fatalf("read ghproutes.go: %v", err)
	}
	for _, want := range []string{
		`mux.HandleFunc("GET /about", About)`,
		`mux.HandleFunc("GET /api", Api)`,
		`mux.HandleFunc("POST /api", Api)`,
		`mux.HandleFunc("POST /submit", Submit)`,
	} {
		if !strings.Contains(string(routes), want) {
			t.Errorf("routes missing %q:\n%s", want, routes)
		}
	}
	if strings.Contains(string(routes), `mux.HandleFunc("GET /submit"`) {
		t.Errorf("GET was added automatically to /submit:\n%s", routes)
	}
}

// TestProjectRequiresPartialGhp checks that required files travel through
// staging: a partial nested in a subdirectory is copied, parsed and inlined
// into the page that requires it before the binary is compiled.
func TestProjectRequiresPartialGhp(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "index.ghp", `<go:require "partials/head.ghp"/>
<main><go= title /></main>
`)
	writeFile(t, src, "partials/head.ghp", `<go:require "../shared/title.ghp"/>
<header><go= title /></header>
`)
	writeFile(t, src, "shared/title.ghp", `<go
	title := "From partial"
/>
<go= title />
`)

	// Keep the staged tree so the generated page can be inspected; Project
	// removes it on return.
	staged, err := Stage(src)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	defer os.RemoveAll(staged)
	if err := CompileWith(src, staged, src, filepath.Join(t.TempDir(), "app"), Options{}); err != nil {
		t.Fatalf("CompileWith: %v", err)
	}

	generated, err := os.ReadFile(filepath.Join(staged, "index.go"))
	if err != nil {
		t.Fatalf("read generated page: %v", err)
	}
	for _, want := range []string{`title := "From partial"`, "<header>", "<main>"} {
		if !strings.Contains(string(generated), want) {
			t.Errorf("generated page missing %q:\n%s", want, generated)
		}
	}
	if strings.Index(string(generated), `title := "From partial"`) > strings.Index(string(generated), "<header>") {
		t.Errorf("require was not expanded before the rest of the page:\n%s", generated)
	}

	// Staging copies .ghp files, so a required partial also appears as a
	// discovered page with its own route. This is documented today's
	// behavior, not the final word on partial routing.
	routes, err := os.ReadFile(filepath.Join(staged, "ghproutes.go"))
	if err != nil {
		t.Fatalf("read ghproutes.go: %v", err)
	}
	if !strings.Contains(string(routes), `mux.HandleFunc("GET /partials/head", partials.Head)`) {
		t.Errorf("unexpected ghproutes.go:\n%s", routes)
	}
}

func TestProjectRequireMissingFile(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "index.ghp", `<go:require "partials/missing.ghp"/>
`)

	err := Project(src, "", "")
	if err == nil {
		t.Fatal("expected a failure when a required file is missing")
	}
	if !strings.Contains(err.Error(), "skipping binary") {
		t.Errorf("error = %q, want mention of skipping binary", err)
	}
}

func TestProjectFailedPage(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")
	writeFile(t, src, "broken.ghp", "<go:if n == 1/>\n")

	err := Project(src, "", "")
	if err == nil {
		t.Fatal("expected failure when a page does not transpile")
	}
	if !strings.Contains(err.Error(), "skipping binary") {
		t.Errorf("error = %q, want mention of skipping binary", err)
	}

	// Routes for the good pages must still be written, but no binary.
	if _, statErr := os.Stat(filepath.Join(src, "ghproutes.go")); statErr != nil {
		t.Errorf("ghproutes.go missing: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(src, "app")); !os.IsNotExist(statErr) {
		t.Errorf("app should not exist on partial failure")
	}
}

func TestProjectRoutesWriteError(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")
	// A directory squatting on the output name makes WriteFile fail.
	if err := os.MkdirAll(filepath.Join(src, "ghproutes.go"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := Project(src, "", ""); err == nil {
		t.Fatal("expected error when routes cannot be written")
	}
}

func TestProjectCompileError(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "main.go", "package main\nfunc\n")
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")

	err := Project(src, "", "")
	if err == nil {
		t.Fatal("expected compile error")
	}
	if !strings.Contains(err.Error(), "go build") {
		t.Errorf("error = %q, want mention of go build", err)
	}
}

func TestStageWalkError(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "unreadable/about.ghp", "<h1>About</h1>\n")
	locked := filepath.Join(src, "unreadable")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	if _, err := Stage(src); err == nil {
		t.Fatal("expected error walking an unreadable dir")
	}
}

func TestStageCopiesGoSum(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "go.mod", "module example.com/site\n\ngo 1.26\n")
	writeFile(t, src, "go.sum", "example.com/dep v1.0.0 h1:abcd=\n")
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")

	tmpDir, err := Stage(src)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	got, err := os.ReadFile(filepath.Join(tmpDir, "go.sum"))
	if err != nil {
		t.Fatalf("go.sum not staged: %v", err)
	}
	if string(got) != "example.com/dep v1.0.0 h1:abcd=\n" {
		t.Errorf("staged go.sum = %q, want original content preserved", got)
	}
}

func TestProjectEntryWritesRoutesToEntry(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")

	entry := filepath.Join(src, "cli")
	writeFile(t, entry, "main.go", "package main\nfunc main() {}\n")
	writeFile(t, entry, "about.ghp", "<h1>About</h1>\n")
	out := filepath.Join(src, "bin", "ghp-server")
	if err := Project(src, entry, out); err != nil {
		t.Fatalf("Project: %v", err)
	}

	if _, err := os.Stat(filepath.Join(entry, "ghproutes.go")); err != nil {
		t.Errorf("ghproutes.go not written to entry dir: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Errorf("binary not at custom output %s: %v", out, err)
	}
}

func TestProjectDefaultOutputIsAppAtRoot(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")

	if err := Project(src, "", ""); err != nil {
		t.Fatalf("Project: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "app")); err != nil {
		t.Errorf("default binary <src>/app missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "ghproutes.go")); err != nil {
		t.Errorf("default ghproutes <src>/ghproutes.go missing: %v", err)
	}
}

func TestReadModule(t *testing.T) {
	dir := t.TempDir()
	gomod := filepath.Join(dir, "go.mod")

	if err := os.WriteFile(gomod, []byte("module example.com/site\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if got := readModule(gomod); got != "example.com/site" {
		t.Errorf("readModule = %q, want %q", got, "example.com/site")
	}

	if got := readModule(filepath.Join(dir, "missing.mod")); got != "" {
		t.Errorf("readModule(missing) = %q, want empty", got)
	}

	if err := os.WriteFile(gomod, []byte("go 1.26\n"), 0o644); err != nil {
		t.Fatalf("rewrite go.mod: %v", err)
	}
	if got := readModule(gomod); got != "" {
		t.Errorf("readModule(no module) = %q, want empty", got)
	}
}

func TestWriteRoutes(t *testing.T) {
	dir := t.TempDir()
	files := []*pages.Page{
		{RelDir: "", FileName: "about", FuncName: "About", PkgName: "main", Route: "/about"},
	}
	tmpRoutes := filepath.Join(dir, "tmp-ghproutes.go")
	routesPath := filepath.Join(dir, "ghproutes.go")

	if err := writeRoutes(files, "example.com/site", tmpRoutes, routesPath); err != nil {
		t.Fatalf("writeRoutes: %v", err)
	}

	for _, p := range []string{tmpRoutes, routesPath} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}

	got, err := os.ReadFile(tmpRoutes)
	if err != nil {
		t.Fatalf("read temp routes: %v", err)
	}
	if !strings.Contains(string(got), "GET /about") {
		t.Errorf("temp routes missing handler:\n%s", got)
	}
}

func TestGoBuildArgs(t *testing.T) {
	plain := strings.Join(goBuildArgs(Options{}, "/tmp/s", "/srv/p", "/o/app"), " ")
	if plain != "build -o /o/app ." {
		t.Errorf("plain args = %q", plain)
	}
	dbg := goBuildArgs(Options{Debug: true}, "/tmp/s", "/srv/p", "/o/app")
	want := []string{"build", "-o", "/o/app", "-gcflags=all=-N -l -trimpath=/tmp/s=>/srv/p", "."}
	if strings.Join(dbg, "|") != strings.Join(want, "|") {
		t.Errorf("debug args = %q, want %q", dbg, want)
	}
}

func TestCompileWithDebugBuildsAndKeepsOriginPaths(t *testing.T) {
	src := minProject(t)
	writeFile(t, src, "about.ghp", "<h1>About</h1>\n")
	staged, err := Stage(src)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	defer os.RemoveAll(staged)

	out := filepath.Join(t.TempDir(), "app")
	if err := CompileWith(src, staged, src, out, Options{Debug: true}); err != nil {
		t.Fatalf("CompileWith: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("binary missing: %v", err)
	}
	gen, err := os.ReadFile(filepath.Join(staged, "about.go"))
	if err != nil {
		t.Fatalf("read generated page: %v", err)
	}
	if !strings.Contains(string(gen), "//line "+filepath.ToSlash(filepath.Join(src, "about.ghp"))+":") {
		t.Errorf("directives do not name the original page:\n%s", gen)
	}
}
