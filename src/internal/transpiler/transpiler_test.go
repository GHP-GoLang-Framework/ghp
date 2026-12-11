package transpiler

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ghp/src/internal/colors"
	"ghp/src/internal/pages"
)

func writePage(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return path
}

func TestTranspileSuccess(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "blog/about.ghp", `<go:import ("strings")/>
<h1>Hello, <go= strings.ToUpper("a") /></h1>
`)
	out := t.TempDir()

	page := pages.NewPage("blog/about.ghp")
	var buf bytes.Buffer
	if err := transpileTo(page, src, out, src, &buf); err != nil {
		t.Fatalf("transpileTo: %v", err)
	}

	got, err := os.ReadFile(page.Go(out))
	if err != nil {
		t.Fatalf("generated file: %v", err)
	}
	if !strings.Contains(string(got), "func About(w http.ResponseWriter, r *http.Request)") {
		t.Errorf("generated handler missing:\n%s", got)
	}

	if !strings.Contains(buf.String(), "["+colors.Green("OK")+"]") {
		t.Errorf("status line missing OK: %q", buf.String())
	}
}

func TestTranspileCarriesPageMethods(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"no tag defaults to GET", "<h1>Hi</h1>\n", []string{"GET"}},
		{"single method", "<go:methods POST/>hi\n", []string{"POST"}},
		{"list", "<go:methods (GET, PUT, DELETE)/>hi\n", []string{"GET", "PUT", "DELETE"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writePage(t, root, "api.ghp", tt.src)
			out := t.TempDir()

			page := pages.NewPage("api.ghp")
			if err := transpileTo(page, root, out, root, &bytes.Buffer{}); err != nil {
				t.Fatalf("transpileTo: %v", err)
			}
			if !reflect.DeepEqual(page.Methods, tt.want) {
				t.Errorf("page.Methods = %#v, want %#v", page.Methods, tt.want)
			}
		})
	}
}

func TestTranspileRequiresNestedGhpFiles(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "pages/index.ghp", `<go:require "partials/head.ghp"/>
<go= title />
`)
	writePage(t, src, "pages/partials/head.ghp", `<go:require "../shared/title.ghp"/>
<h2><go= title /></h2>
`)
	writePage(t, src, "pages/shared/title.ghp", `<go
	title := "Hello"
/>
<go= title />
`)
	out := t.TempDir()

	page := pages.NewPage("pages/index.ghp")
	if err := transpileTo(page, src, out, src, &bytes.Buffer{}); err != nil {
		t.Fatalf("transpileTo: %v", err)
	}
	got, err := os.ReadFile(page.Go(out))
	if err != nil {
		t.Fatalf("generated file: %v", err)
	}
	for _, want := range []string{`title := "Hello"`, `<h2>`, `fmt.Sprint(title)`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("generated file missing %q:\n%s", want, got)
		}
	}
	// The included declaration runs before the page's echo of title.
	if strings.Index(string(got), `title := "Hello"`) > strings.Index(string(got), `fmt.Sprint(title)`) {
		t.Errorf("required statement was emitted after the page's echo:\n%s", got)
	}
}

func TestTranspileRequireMissingFile(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "index.ghp", `<go:require "partials/missing.ghp"/>
`)
	out := t.TempDir()

	page := pages.NewPage("index.ghp")
	err := transpileTo(page, src, out, src, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected a missing-file error")
	}
	if !strings.Contains(err.Error(), `require "partials/missing.ghp"`) {
		t.Errorf("error = %q, want the require path", err)
	}
	if _, statErr := os.Stat(page.Go(out)); !os.IsNotExist(statErr) {
		t.Errorf("no .go file should be written on failure")
	}
}

func TestTranspileRequireCycle(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "a.ghp", `<go:require "b.ghp"/>`)
	writePage(t, src, "b.ghp", `<go:require "a.ghp"/>`)
	out := t.TempDir()

	page := pages.NewPage("a.ghp")
	err := transpileTo(page, src, out, src, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected a cycle error")
	}
	if !strings.Contains(err.Error(), "<go:require> cycle") {
		t.Errorf("error = %q, want a cycle report", err)
	}
}

func TestLoadRequiredAbsolutePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "part.ghp")
	writePage(t, dir, "part.ghp", "hi")
	source, resolved, err := loadRequired("", path)
	if err != nil {
		t.Fatalf("loadRequired: %v", err)
	}
	if source != "hi" {
		t.Errorf("source = %q, want %q", source, "hi")
	}
	if resolved != filepath.ToSlash(path) {
		t.Errorf("resolved = %q, want %q", resolved, filepath.ToSlash(path))
	}
}

func TestTranspileReadError(t *testing.T) {
	src := t.TempDir()
	out := t.TempDir()

	page := pages.NewPage("missing.ghp")
	var buf bytes.Buffer
	err := transpileTo(page, src, out, src, &buf)
	if err == nil {
		t.Fatal("expected error for missing page")
	}
	if !strings.Contains(buf.String(), "["+colors.Red("FAIL")+"]") {
		t.Errorf("status line missing FAIL: %q", buf.String())
	}
	if _, statErr := os.Stat(page.Go(out)); !os.IsNotExist(statErr) {
		t.Errorf("no .go file should be written on failure")
	}
}

func TestTranspileParseError(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "broken.ghp", "<go:if n == 1/>\n")
	out := t.TempDir()

	page := pages.NewPage("broken.ghp")
	err := transpileTo(page, src, out, src, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected parse error")
	}
}

func TestTranspileCodegenError(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "/dup.ghp", `<go:import ("strings")/>
<go:import ("strings" as s)/>
`)
	out := t.TempDir()

	page := pages.NewPage("dup.ghp")
	err := transpileTo(page, src, out, src, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected alias conflict error")
	}
}

func TestTranspilePublic(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "index.ghp", "<h1>Home</h1>\n")
	out := t.TempDir()

	page := pages.NewPage("index.ghp")
	if err := Transpile(page, src, out); err != nil {
		t.Fatalf("Transpile: %v", err)
	}
	if _, err := os.Stat(page.Go(out)); err != nil {
		t.Errorf("generated file missing: %v", err)
	}
}

func TestTranspileMkdirError(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "about.ghp", "<h1>About</h1>\n")
	out := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(out, []byte("file"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	page := pages.NewPage("about.ghp")
	err := transpileTo(page, src, out, src, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected mkdir error")
	}
	if !strings.Contains(err.Error(), "mkdir") {
		t.Errorf("error = %q, want mention of mkdir", err)
	}
}

func TestTranspileWriteError(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "about.ghp", "<h1>About</h1>\n")
	out := t.TempDir()
	// A directory squatting on the output makes WriteFile fail.
	if err := os.MkdirAll(filepath.Join(out, "about.go"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	page := pages.NewPage("about.ghp")
	err := transpileTo(page, src, out, src, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected write error")
	}
	if !strings.Contains(err.Error(), "write") {
		t.Errorf("error = %q, want mention of write", err)
	}
}

func TestStatusCol(t *testing.T) {
	if got := statusCol(100); got != 80 {
		t.Errorf("statusCol(100) = %d, want 80", got)
	}
	if got := statusCol(40); got != 32 {
		t.Errorf("statusCol(40) = %d, want 32", got)
	}
}

func TestTranspileTopLevelNoRelDir(t *testing.T) {
	src := t.TempDir()
	writePage(t, src, "index.ghp", "<h1>Home</h1>\n")
	out := t.TempDir()

	page := pages.NewPage("index.ghp")
	if err := transpileTo(page, src, out, src, &bytes.Buffer{}); err != nil {
		t.Fatalf("transpileTo: %v", err)
	}
}

func TestTranspileFromPointsDirectivesAtOrigin(t *testing.T) {
	staged := t.TempDir()
	origin := t.TempDir()
	writePage(t, staged, "blog/post.ghp", "<h1>Post</h1>\n")
	out := t.TempDir()

	page := pages.NewPage("blog/post.ghp")
	if err := TranspileFrom(page, staged, out, origin); err != nil {
		t.Fatalf("TranspileFrom: %v", err)
	}
	got, err := os.ReadFile(page.Go(out))
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}
	want := "//line " + filepath.ToSlash(filepath.Join(origin, "blog", "post.ghp")) + ":"
	if !strings.Contains(string(got), want) {
		t.Errorf("generated file lacks directive %q:\n%s", want, got)
	}
	if strings.Contains(string(got), filepath.ToSlash(staged)) {
		t.Errorf("generated file mentions the staged dir %q:\n%s", staged, got)
	}
}
