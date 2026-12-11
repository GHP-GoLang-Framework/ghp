// Package transpiler converts one .ghp page into its generated Go file:
// it reads the source (pages), parses it (parser) and emits the handler
// function (codegen), writing the .go file next to the .ghp origin.
package transpiler

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/term"

	"ghp/src/internal/colors"
	"ghp/src/internal/fsutil"
	"ghp/src/internal/pages"
	"ghp/src/internal/parser"
	"ghp/src/internal/transpiler/codegen"
)

// Transpile converts the .ghp page described by page into its generated
// .go file: it reads the page from src and writes the handler to out,
// reporting progress to the standard output. Ex: src /srv/pages,
// out /tmp/ghp-x, blog/about.ghp -> /tmp/ghp-x/blog/about.go.
func Transpile(page *pages.Page, src string, out string) error {
	return TranspileFrom(page, src, out, src)
}

// TranspileFrom is Transpile with the `//line` directives pointing at the
// page under origin instead of under src. Builds transpile a staged copy of
// the project that is deleted afterwards, so origin is the real project
// dir: debuggers and compiler errors then resolve to files that still
// exist. Ex: src /tmp/ghp-stage-1, origin /srv/pages, blog/about.ghp ->
// directives name /srv/pages/blog/about.ghp.
func TranspileFrom(page *pages.Page, src, out, origin string) error {
	return transpileTo(page, src, out, origin, os.Stdout)
}

// transpileTo is TranspileFrom with the status output directed to w, so
// tests can capture it instead of touching the real stdout.
func transpileTo(page *pages.Page, src, out, origin string, w io.Writer) error {
	err := transpile(page, src, out, origin)
	name := colors.Yellow(page.FileName + ".ghp")
	if page.RelDir != "" {
		name = page.RelDir + "/" + name
	}

	status := ""
	if err != nil {
		status = colors.Red("FAIL")
	} else {
		status = colors.Green("OK")
	}

	line := "  " + colors.Cyan(name)
	fmt.Fprintf(w, "%s%s\n", colors.Dots(line, statusCol(width())), "["+status+"]")
	return err
}

// width returns the terminal's column count, falling back to 80 when it
// cannot be determined (e.g. output redirected).
func width() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 {
		return 80
	}
	return w
}

// statusCol places the status at roughly 80% of the terminal width.
func statusCol(w int) int {
	return w * 8 / 10
}

// loadRequired implements parser.SourceLoader for pages on disk. Relative
// paths are resolved from the directory of the file containing the tag, and
// the returned path is absolute so a nested require resolves from its own
// directory and cycles can be recognized.
func loadRequired(from, path string) (string, string, error) {
	full := path
	if !filepath.IsAbs(path) {
		dir := "."
		if from != "" {
			dir = filepath.Dir(from)
		}
		full = filepath.Join(dir, path)
	}

	abs, err := filepath.Abs(full)
	if err != nil {
		return "", "", fmt.Errorf("resolve %q: %w", path, err)
	}
	data, err := fsutil.ReadFile(full)
	if err != nil {
		return "", "", err
	}
	return string(data), filepath.ToSlash(abs), nil
}

func transpile(page *pages.Page, src, out, origin string) error {
	ghpPath := page.Ghp(src)
	content, err := fsutil.ReadFile(ghpPath)
	if err != nil {
		return err
	}

	// Requires resolve against the file that contains the tag, and the
	// canonical path keeps nested requires and cycle detection consistent.
	rootPath, err := filepath.Abs(ghpPath)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", ghpPath, err)
	}
	program, err := parser.ParseWith(string(content), filepath.ToSlash(rootPath), loadRequired)
	if err != nil {
		return fmt.Errorf("parse %s: %w", ghpPath, err)
	}
	// Methods are a page-level declaration: route generation reads them
	// from the Page, not from the Program, so carry them over here.
	page.Methods = program.Methods

	// Directives carry the absolute path of the .ghp under origin so
	// compiler errors, stack traces and debuggers resolve to the template
	// wherever the staged .go file lives.
	originGhp := page.Ghp(origin)
	absGhp, err := filepath.Abs(originGhp)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", originGhp, err)
	}
	goSrc, err := codegen.AssembleFile(page.PkgName, page.FuncName, filepath.ToSlash(absGhp), program)
	if err != nil {
		return fmt.Errorf("codegen %s: %w", ghpPath, err)
	}

	goPath := page.Go(out)
	if err := fsutil.WriteFile(goPath, []byte(goSrc), 0o644); err != nil {
		return err
	}
	return nil
}
