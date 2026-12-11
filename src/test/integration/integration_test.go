// Package integration exercises multiple packages together (parser+codegen+project)
// or calls real `go build`, without needing the compiled `ghp` binary.
package integration

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ghp/src/internal/build"
	"ghp/src/internal/parser"
	"ghp/src/internal/transpiler/codegen"
)

// TestParseAssembleBuild is the GHP-11 end-to-end acceptance criterion:
// a page combining all 7 tag kinds has to produce a .go file that
// actually compiles with `go build`, not just parse cleanly on its own.
func TestParseAssembleBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped in short mode (go test -short)")
	}

	src := `<go:import ("strings")/>
<go
	name := "World"
/>
<h1>Hello, <go= strings.ToUpper(name) />!</h1>
<go:if (len(name) > 3)/>
<p>Long name</p>
<go:else/>
<p>Short name</p>
<go:endif/>
<go:for i := 0; i < 3; i++/>
<go:switch i/>
<go:case 0/>
<p>zero</p>
<go:default/>
<p>other</p>
<go:endswitch/>
<go:endfor/>
`

	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parser.Parse: %v", err)
	}

	out, err := codegen.Assemble("pages", "Index", prog)
	if err != nil {
		t.Fatalf("codegen.Assemble: %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.go"), []byte(out), 0o644); err != nil {
		t.Fatalf("write index.go: %v", err)
	}
	goMod := "module pages\n\ngo 1.26\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if buildOut, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s\n---\ngenerated file:\n%s", err, buildOut, out)
	}
}

// TestParseAssembleBuildElif verifies that <go:elif/> compiles into
// valid Go through the full parser → codegen → go build pipeline.
func TestParseAssembleBuildElif(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped in short mode (go test -short)")
	}

	src := `<go:import ("fmt")/>
<go
	n := 2
/>
<go:if n == 1/>
<p>one</p>
<go:elif n == 2/>
<p>two</p>
<go:elif n == 3/>
<p>three</p>
<go:else/>
<p>other</p>
<go:endif/>
<go= fmt.Sprintf("done:%d", n) />
`

	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parser.Parse: %v", err)
	}

	out, err := codegen.Assemble("pages", "Elif", prog)
	if err != nil {
		t.Fatalf("codegen.Assemble: %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "elif.go"), []byte(out), 0o644); err != nil {
		t.Fatalf("write elif.go: %v", err)
	}
	goMod := "module pages\n\ngo 1.26\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if buildOut, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s\n---\ngenerated file:\n%s", err, buildOut, out)
	}
}

// writeProjectFile creates one file of the throwaway project used by the
// method-routing tests.
func writeProjectFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// TestHTTPMethodsServeRealRequests builds a real GHP project, starts the
// binary and checks what net/http actually serves. It covers the whole
// feature: tag parsing, codegen, route generation and ServeMux dispatch,
// including the 405 a method outside the declared set must produce.
func TestHTTPMethodsServeRealRequests(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped in short mode (go test -short)")
	}

	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module example.com/site\n\ngo 1.26\n")
	writeProjectFile(t, root, "main.go", `package main

import (
	"log"
	"net/http"
	"os"
)

func main() {
	mux := http.NewServeMux()
	AddRoutes(mux)
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux))
}
`)
	// No index page on purpose: Go's "GET /" pattern is a catch-all and
	// would answer GET /submit itself, hiding a missing GET route.
	writeProjectFile(t, root, "home.ghp", "home <go= r.Method />\n")
	writeProjectFile(t, root, "api.ghp", "<go:methods (GET, POST)/>api <go= r.Method />\n")
	writeProjectFile(t, root, "submit.ghp", "<go:methods POST/>submit <go= r.Method />\n")
	writeProjectFile(t, root, "verbs.ghp", "<go:methods (PUT, PATCH, DELETE)/>verbs <go= r.Method />\n")

	bin := filepath.Join(root, "server")
	if err := build.Project(root, "", bin); err != nil {
		t.Fatalf("build.Project: %v", err)
	}

	// Reserve a free port, then hand it to the server through PORT.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "PORT="+port)
	var serverOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &serverOut, &serverOut
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	base := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(base + "/")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v\n%s", err, serverOut.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
	}{
		{"default page is GET only", "GET", "/home", http.StatusOK, "home GET"},
		{"default page rejects POST", "POST", "/home", http.StatusMethodNotAllowed, ""},
		{"declared GET works", "GET", "/api", http.StatusOK, "api GET"},
		{"declared POST works", "POST", "/api", http.StatusOK, "api POST"},
		{"undeclared method is rejected", "DELETE", "/api", http.StatusMethodNotAllowed, ""},
		{"POST without GET has no GET route", "GET", "/submit", http.StatusMethodNotAllowed, ""},
		{"POST without GET still serves POST", "POST", "/submit", http.StatusOK, "submit POST"},
		{"PUT works", "PUT", "/verbs", http.StatusOK, "verbs PUT"},
		{"PATCH works", "PATCH", "/verbs", http.StatusOK, "verbs PATCH"},
		{"DELETE works", "DELETE", "/verbs", http.StatusOK, "verbs DELETE"},
		{"undeclared GET on a verbs page", "GET", "/verbs", http.StatusMethodNotAllowed, ""},
	}

	check := func(t *testing.T, method, path string, wantStatus int, wantBody string) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if resp.StatusCode != wantStatus {
			t.Errorf("%s %s status = %d, want %d; body: %q", method, path, resp.StatusCode, wantStatus, body)
		}
		if wantBody != "" && !strings.Contains(string(body), wantBody) {
			t.Errorf("%s %s body = %q, want it to contain %q", method, path, body, wantBody)
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check(t, tt.method, tt.path, tt.wantStatus, tt.wantBody)
		})
	}

	// Hammer the live server with the successful cases under -race: route
	// registration and handler state must hold up across many requests, not
	// just the first one after startup.
	for round := 0; round < 20; round++ {
		for _, tt := range tests {
			if tt.wantStatus == http.StatusOK {
				check(t, tt.method, tt.path, tt.wantStatus, tt.wantBody)
			}
		}
	}
}

// serveProject builds a throwaway GHP project, starts its binary on a free
// port and returns the base URL. Cleanup stops the process at test end.
func serveProject(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module example.com/site\n\ngo 1.26\n")
	writeProjectFile(t, root, "main.go", `package main

import (
	"log"
	"net/http"
	"os"
)

func main() {
	mux := http.NewServeMux()
	AddRoutes(mux)
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux))
}
`)
	for rel, content := range files {
		writeProjectFile(t, root, rel, content)
	}

	bin := filepath.Join(root, "server")
	if err := build.Project(root, "", bin); err != nil {
		t.Fatalf("build.Project: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "PORT="+port)
	var serverOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &serverOut, &serverOut
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	base := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(base + "/")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v\n%s", err, serverOut.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return base
}

// TestRequireServesNestedPartials proves a real server renders content from
// a required GHP file whose own require points at a third file. Every level
// is parsed as GHP: the Go statement defines a variable that both the
// partial and the page echo.
func TestRequireServesNestedPartials(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped in short mode (go test -short)")
	}

	base := serveProject(t, map[string]string{
		"index.ghp": `<go:require "partials/head.ghp"/>
<body><go= title /></body>
`,
		"partials/head.ghp": `<go:require "../shared/title.ghp"/>
<header><go= title /></header>
`,
		"shared/title.ghp": `<go
	title := "Included"
/>
<go= title />
`,
	})

	client := &http.Client{Timeout: 2 * time.Second}
	for round := 0; round < 5; round++ {
		resp, err := client.Get(base + "/")
		if err != nil {
			t.Fatalf("GET /: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %q", resp.StatusCode, body)
		}
		for _, want := range []string{"<header>Included</header>", "<body>Included</body>"} {
			if !strings.Contains(string(body), want) {
				t.Errorf("body = %q, want it to contain %q", body, want)
			}
		}
	}
}

// TestLineDirectivesPointToGhp proves compiler errors in generated code
// resolve to the original .ghp line, the foundation for debugger support.
func TestLineDirectivesPointToGhp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped in short mode (go test -short)")
	}

	src := "<h1>Title</h1>\n<p>\n<go= undefinedName />\n</p>\n"
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parser.Parse: %v", err)
	}
	ghp := "/abs/pages/index.ghp"
	out, err := codegen.AssembleFile("pages", "Index", ghp, prog)
	if err != nil {
		t.Fatalf("AssembleFile: %v", err)
	}

	dir := t.TempDir()
	for name, body := range map[string]string{"index.go": out, "go.mod": "module pages\n\ngo 1.26\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"build", "./..."}, {"vet", "./..."}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		got, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("go %s succeeded, want undefined-name error", args[0])
		}
		if want := ghp + ":3:"; !strings.Contains(string(got), want) {
			t.Errorf("go %s output lacks %q:\n%s", args[0], want, got)
		}
	}
}
