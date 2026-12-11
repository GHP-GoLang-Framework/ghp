package parser

import (
	"fmt"
	pathpkg "path"
	"reflect"
	"strings"
	"testing"

	"ghp/src/internal/ast"
)

// recordingLoader resolves paths like a filesystem, but from an in-memory
// map so tests can assert both the result and the directory used for every
// nested require.
type recordingLoader struct {
	files map[string]string
	calls []string
}

func (l *recordingLoader) load(from, path string) (string, string, error) {
	l.calls = append(l.calls, from+"|"+path)
	resolved := path
	if !pathpkg.IsAbs(path) {
		resolved = pathpkg.Join(pathpkg.Dir(from), path)
	}
	source, ok := l.files[resolved]
	if !ok {
		return "", "", fmt.Errorf("read %s: no such file", resolved)
	}
	return source, resolved, nil
}

func nodeKinds(nodes []ast.Node) []string {
	kinds := make([]string, 0, len(nodes))
	for _, n := range nodes {
		kinds = append(kinds, fmt.Sprintf("%T", n))
	}
	return kinds
}

func textValues(nodes []ast.Node) []string {
	var values []string
	ast.Walk(nodes, func(n ast.Node) {
		if text, ok := n.(*ast.Text); ok {
			values = append(values, text.Value)
		}
	})
	return values
}

func TestParseRequireExpandsAtTagPosition(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{
		"/site/partials/head.ghp": "<go\nx := 1\n/><h2>Head</h2>\n",
	}}
	src := "<go:require \"partials/head.ghp\"/>\n<go= x />\n"

	prog, err := ParseWith(src, "/site/index.ghp", loader.load)
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	// The required statement comes first, so the page can use x in the
	// echo that follows it; the tag itself is gone from the tree.
	want := []string{"*ast.Statement", "*ast.Text", "*ast.Text", "*ast.Echo", "*ast.Text"}
	if got := nodeKinds(prog.Nodes); !reflect.DeepEqual(got, want) {
		t.Errorf("node kinds = %#v, want %#v", got, want)
	}
	if got := prog.Nodes[0].(*ast.Statement).Code; got != "x := 1" {
		t.Errorf("statement = %q, want %q", got, "x := 1")
	}
	if got := prog.Nodes[3].(*ast.Echo).Expr; got != "x" {
		t.Errorf("echo = %q, want %q", got, "x")
	}
	if wantCalls := []string{"/site/index.ghp|partials/head.ghp"}; !reflect.DeepEqual(loader.calls, wantCalls) {
		t.Errorf("loader calls = %#v, want %#v", loader.calls, wantCalls)
	}
}

func TestParseRequireNestedFiles(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{
		"/site/a.ghp":     "<a>\n<go:require \"sub/b.ghp\"/>\n</a>\n",
		"/site/sub/b.ghp": "<b>\n<go:require \"c.ghp\"/>\n</b>\n",
		"/site/sub/c.ghp": "<c/>\n",
	}}
	src := "<go:require \"a.ghp\"/>\nroot\n"

	prog, err := ParseWith(src, "/site/index.ghp", loader.load)
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	want := []string{"<a>\n", "<b>\n", "<c/>\n", "\n</b>\n", "\n</a>\n", "\nroot\n"}
	if got := textValues(prog.Nodes); !reflect.DeepEqual(got, want) {
		t.Errorf("text nodes = %#v, want %#v", got, want)
	}
	wantCalls := []string{
		"/site/index.ghp|a.ghp",
		"/site/a.ghp|sub/b.ghp",
		"/site/sub/b.ghp|c.ghp",
	}
	if !reflect.DeepEqual(loader.calls, wantCalls) {
		t.Errorf("loader calls = %#v, want %#v", loader.calls, wantCalls)
	}
}

func TestParseRequireDiamondIsNotACycle(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{
		"/site/a.ghp":      "A<go:require \"shared.ghp\"/>",
		"/site/b.ghp":      "B<go:require \"shared.ghp\"/>",
		"/site/shared.ghp": "S",
	}}
	prog, err := ParseWith("<go:require \"a.ghp\"/><go:require \"b.ghp\"/>", "/site/index.ghp", loader.load)
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	if got, want := textValues(prog.Nodes), []string{"A", "S", "B", "S"}; !reflect.DeepEqual(got, want) {
		t.Errorf("text nodes = %#v, want %#v", got, want)
	}
}

func TestParseRequireRejectsCycles(t *testing.T) {
	tests := []struct {
		name    string
		from    string
		src     string
		files   map[string]string
		wantErr string
	}{
		{
			name: "self require",
			from: "/site/index.ghp",
			src:  `<go:require "index.ghp"/>`,
			files: map[string]string{
				"/site/index.ghp": `<go:require "index.ghp"/>`,
			},
			wantErr: "line 1: <go:require> cycle: /site/index.ghp -> /site/index.ghp",
		},
		{
			name: "two-file cycle",
			from: "/site/index.ghp",
			src:  `<go:require "a.ghp"/>`,
			files: map[string]string{
				"/site/a.ghp": `<go:require "b.ghp"/>`,
				"/site/b.ghp": `<go:require "a.ghp"/>`,
			},
			wantErr: "/site/b.ghp:1: <go:require> cycle: /site/index.ghp -> /site/a.ghp:1 -> /site/b.ghp:1 -> /site/a.ghp",
		},
		{
			name: "cycle with an off-by-one line",
			from: "/site/index.ghp",
			src:  `<go:require "a.ghp"/>`,
			files: map[string]string{
				"/site/a.ghp": "\n<go:require \"b.ghp\"/>",
				"/site/b.ghp": "\n\n<go:require \"a.ghp\"/>",
			},
			wantErr: "/site/b.ghp:3: <go:require> cycle: /site/index.ghp -> /site/a.ghp:1 -> /site/b.ghp:2 -> /site/a.ghp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := &recordingLoader{files: tt.files}
			_, err := ParseWith(tt.src, tt.from, loader.load)
			if err == nil {
				t.Fatalf("ParseWith() = nil error, want %q", tt.wantErr)
			}
			if err.Error() != tt.wantErr {
				t.Errorf("ParseWith() error = %q, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseRequireErrors(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{}}

	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{"empty payload", `<go:require/>`, "line 1: <go:require> requires a quoted file path"},
		{"unquoted path", `<go:require partial.ghp/>`, "line 1: <go:require> path partial.ghp must be a non-empty quoted string"},
		{"empty path", `<go:require ""/>`, `line 1: <go:require> path "" must be a non-empty quoted string`},
		{"rune literal", `<go:require 'a'/>`, "line 1: <go:require> path 'a' must be a non-empty quoted string"},
		{"two paths", `<go:require "a" "b"/>`, `line 1: <go:require> path "a" "b" must be a non-empty quoted string`},
		{"missing file", `<go:require "missing.ghp"/>`, "line 1: require \"missing.ghp\": read /site/missing.ghp: no such file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseWith(tt.src, "/site/index.ghp", loader.load)
			if err == nil {
				t.Fatalf("ParseWith(%q) = nil error, want %q", tt.src, tt.wantErr)
			}
			if err.Error() != tt.wantErr {
				t.Errorf("ParseWith(%q) error = %q, want %q", tt.src, err, tt.wantErr)
			}
		})
	}
}

func TestParseRequireWithoutLoader(t *testing.T) {
	_, err := Parse(`<go:require "a.ghp"/>`)
	want := "line 1: <go:require> needs a file loader (use ParseWith)"
	if err == nil || err.Error() != want {
		t.Errorf("Parse() error = %v, want %q", err, want)
	}
}

func TestParseRequireAcceptsRawStringPath(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{"/site/part.ghp": "ok"}}
	prog, err := ParseWith("`<go:require `part.ghp`/>`", "/site/index.ghp", loader.load)
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	// The punctuation before and after the tag is also text; what matters
	// is that the raw-string path resolved and its content was inlined.
	want := []string{"`", "ok", "`"}
	if got := textValues(prog.Nodes); !reflect.DeepEqual(got, want) {
		t.Errorf("text nodes = %#v, want %#v", got, want)
	}
}

func TestParseRequireInterpretsRequiredGhp(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{
		"/site/layout.ghp": `<go:import ("strings")/>
<go:methods (GET, POST)/>
<go:if ok/><go= strings.ToUpper("hi") /><go:else/>no<go:endif/>
<go:for i := 0; i < 2; i++/>x<go:endfor/>
`,
	}}
	prog, err := ParseWith(`<go:require "layout.ghp"/>`, "/site/index.ghp", loader.load)
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	wantKinds := []string{
		"*ast.Import", "*ast.Text", "*ast.Methods", "*ast.Text",
		"*ast.If", "*ast.Text", "*ast.For", "*ast.Text",
	}
	if got := nodeKinds(prog.Nodes); !reflect.DeepEqual(got, wantKinds) {
		t.Errorf("node kinds = %#v, want %#v", got, wantKinds)
	}
	if _, ok := prog.Imports["strings"]; !ok {
		t.Errorf("import from the required file was lost: %#v", prog.Imports)
	}
	if want := []string{"GET", "POST"}; !reflect.DeepEqual(prog.Methods, want) {
		t.Errorf("Program.Methods = %#v, want %#v", prog.Methods, want)
	}
}

func TestParseRequireInsideIfBody(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{"/site/part.ghp": `<go= x />`}}
	prog, err := ParseWith(`<go:if ok/><go:require "part.ghp"/><go:endif/>`, "/site/index.ghp", loader.load)
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	ifNode, ok := prog.Nodes[0].(*ast.If)
	if !ok {
		t.Fatalf("node[0] = %T, want *ast.If", prog.Nodes[0])
	}
	if got := nodeKinds(ifNode.Then); !reflect.DeepEqual(got, []string{"*ast.Echo"}) {
		t.Errorf("if body = %#v, want the required echo", got)
	}
}

func TestParseRequireReportsErrorFromRequiredFile(t *testing.T) {
	loader := &recordingLoader{files: map[string]string{
		"/site/bad.ghp": "text\n<go:if a/>\n",
	}}
	_, err := ParseWith(`<go:require "bad.ghp"/>`, "/site/index.ghp", loader.load)
	want := "/site/bad.ghp:2: <go:if> missing <go:endif/>"
	if err == nil || err.Error() != want {
		t.Errorf("ParseWith() error = %v, want %q", err, want)
	}
}

// TestParseRequireDepthMatrix drives chains of 1..8 files. Every level must
// be expanded in order, and the deepest file's nodes must reach the root.
func TestParseRequireDepthMatrix(t *testing.T) {
	for depth := 1; depth <= 8; depth++ {
		files := make(map[string]string)
		for i := 0; i < depth; i++ {
			file := fmt.Sprintf("/site/f%d.ghp", i)
			if i == depth-1 {
				files[file] = "deep\n"
				continue
			}
			files[file] = fmt.Sprintf("L%d<go:require \"f%d.ghp\"/>", i, i+1)
		}
		loader := &recordingLoader{files: files}
		prog, err := ParseWith(`<go:require "f0.ghp"/>`, "/site/index.ghp", loader.load)
		if err != nil {
			t.Fatalf("depth %d: ParseWith: %v", depth, err)
		}

		want := make([]string, 0, depth)
		for i := 0; i < depth-1; i++ {
			want = append(want, fmt.Sprintf("L%d", i))
		}
		want = append(want, "deep\n")
		if got := textValues(prog.Nodes); !reflect.DeepEqual(got, want) {
			t.Errorf("depth %d text nodes = %#v, want %#v", depth, got, want)
		}
		if len(loader.calls) != depth {
			t.Errorf("depth %d loader calls = %d, want %d", depth, len(loader.calls), depth)
		}
	}
}

// TestParseRequireCycleLengths checks cycles from a self-require up to a
// six-file loop; the chain in the error must name every file involved.
func TestParseRequireCycleLengths(t *testing.T) {
	for length := 1; length <= 6; length++ {
		files := make(map[string]string)
		var chain []string
		for i := 0; i < length; i++ {
			next := (i + 1) % length
			files[fmt.Sprintf("/site/f%d.ghp", i)] = fmt.Sprintf(`<go:require "f%d.ghp"/>`, next)
			chain = append(chain, fmt.Sprintf("/site/f%d.ghp:1", i))
		}
		loader := &recordingLoader{files: files}
		_, err := ParseWith(`<go:require "f0.ghp"/>`, "/site/index.ghp", loader.load)
		if err == nil {
			t.Fatalf("length %d: ParseWith() = nil error, want a cycle", length)
		}
		wantChain := strings.Join(append([]string{"/site/index.ghp"}, chain...), " -> ")
		wantChain += " -> /site/f0.ghp"
		if !strings.Contains(err.Error(), wantChain) {
			t.Errorf("length %d error = %q, want chain %q", length, err, wantChain)
		}
	}
}

func FuzzParseRequirePath(f *testing.F) {
	for _, seed := range []string{`"a.ghp"`, "`a.ghp`", "", `a.ghp`, `""`, `"a" "b"`, "'a'", `"../up.ghp"`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, payload string) {
		path, err := parseRequirePath(payload)
		if err != nil {
			if err.Error() == "" {
				t.Fatal("parseRequirePath returned an empty error message")
			}
			return
		}
		if path == "" {
			t.Fatal("parseRequirePath succeeded with an empty path")
		}
		if !strings.HasPrefix(payload, `"`) && !strings.HasPrefix(payload, "`") {
			t.Errorf("parseRequirePath(%q) accepted an unquoted path", payload)
		}
	})
}
