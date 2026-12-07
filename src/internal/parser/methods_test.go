package parser

import (
	"reflect"
	"strings"
	"testing"

	"ghp/src/internal/ast"
)

func TestParseMethods(t *testing.T) {
	tests := []struct {
		name        string
		src         string
		wantValues  []string
		wantMethods []string
		wantErr     string
	}{
		{
			name:        "no tag defaults to GET",
			src:         "<h1>Home</h1>",
			wantMethods: []string{"GET"},
		},
		{
			name:        "one method without parentheses",
			src:         "<go:methods POST/>home",
			wantValues:  []string{"POST"},
			wantMethods: []string{"POST"},
		},
		{
			name:        "list in parentheses",
			src:         "<go:methods (GET, POST)/>home",
			wantValues:  []string{"GET", "POST"},
			wantMethods: []string{"GET", "POST"},
		},
		{
			name:        "list over several lines",
			src:         "<go:methods (\n\tGET,\n\tPUT,\n\tPATCH,\n\tDELETE\n)/>home",
			wantValues:  []string{"GET", "PUT", "PATCH", "DELETE"},
			wantMethods: []string{"GET", "PUT", "PATCH", "DELETE"},
		},
		{
			name:        "names are case-insensitive",
			src:         "<go:methods (get, post)/>home",
			wantValues:  []string{"GET", "POST"},
			wantMethods: []string{"GET", "POST"},
		},
		{
			name:        "duplicates are collapsed in the page's method set",
			src:         "<go:methods (GET, POST, GET)/>home",
			wantValues:  []string{"GET", "POST", "GET"},
			wantMethods: []string{"GET", "POST"},
		},
		{
			name:        "several tags merge in source order",
			src:         "<go:methods GET/>\n<go:methods (DELETE, POST)/>home",
			wantValues:  []string{"GET"},
			wantMethods: []string{"GET", "DELETE", "POST"},
		},
		{
			name:    "empty tag",
			src:     "<go:methods/>home",
			wantErr: "line 1: <go:methods> requires at least one HTTP method",
		},
		{
			name:    "empty list",
			src:     "<go:methods ()/>home",
			wantErr: "line 1: <go:methods> requires at least one HTTP method",
		},
		{
			name:    "unbalanced parentheses",
			src:     "<go:methods GET)/>home",
			wantErr: "line 1: <go:methods> parentheses must be balanced",
		},
		{
			name:    "unsupported method",
			src:     "<go:methods FETCH/>home",
			wantErr: `line 1: <go:methods> unsupported HTTP method "FETCH" (use GET, POST, PUT, PATCH or DELETE)`,
		},
		{
			name:    "two names without a separator are not two methods",
			src:     "<go:methods GET POST/>home",
			wantErr: `line 1: <go:methods> unsupported HTTP method "GET POST" (use GET, POST, PUT, PATCH or DELETE)`,
		},
		{
			name:    "quoted method name",
			src:     `<go:methods ("GET")/>home`,
			wantErr: `line 1: <go:methods> unsupported HTTP method "\"GET\"" (use GET, POST, PUT, PATCH or DELETE)`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prog, err := Parse(tt.src)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("Parse(%q) = nil error, want %q", tt.src, tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Errorf("Parse(%q) error = %q, want %q", tt.src, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.src, err)
			}
			if !reflect.DeepEqual(prog.Methods, tt.wantMethods) {
				t.Errorf("Program.Methods = %#v, want %#v", prog.Methods, tt.wantMethods)
			}

			var nodes []*ast.Methods
			for _, n := range prog.Nodes {
				if m, ok := n.(*ast.Methods); ok {
					nodes = append(nodes, m)
				}
			}
			if tt.wantValues == nil {
				if len(nodes) != 0 {
					t.Fatalf("got %d Methods nodes, want none", len(nodes))
				}
				return
			}
			if len(nodes) == 0 {
				t.Fatal("no Methods node in the tree")
			}
			if !reflect.DeepEqual(nodes[0].Values, tt.wantValues) {
				t.Errorf("Methods.Values = %#v, want %#v", nodes[0].Values, tt.wantValues)
			}
		})
	}
}

// TestParseMethodsAllSubsets covers every non-empty subset of the supported
// methods (31 cases) in four spellings. It is deliberately exhaustive: the
// declared set is what gets registered as routes, so a single lost or
// auto-added method would change which requests a real server accepts.
func TestParseMethodsAllSubsets(t *testing.T) {
	all := []string{"GET", "POST", "PUT", "PATCH", "DELETE"}
	for mask := 1; mask < 1<<len(all); mask++ {
		var subset []string
		for i, name := range all {
			if mask&(1<<i) != 0 {
				subset = append(subset, name)
			}
		}

		forms := []struct {
			name string
			src  string
		}{
			{"parenthesized", "<go:methods (" + strings.Join(subset, ", ") + ")/>hi"},
			{"multiline", "<go:methods (\n\t" + strings.Join(subset, ",\n\t") + "\n)/>hi"},
			{"lowercase", "<go:methods (" + strings.ToLower(strings.Join(subset, ", ")) + ")/>hi"},
		}
		if len(subset) == 1 {
			forms = append(forms, struct {
				name string
				src  string
			}{"bare", "<go:methods " + subset[0] + "/>hi"})
		}

		for _, form := range forms {
			t.Run(strings.Join(subset, "+")+"/"+form.name, func(t *testing.T) {
				prog, err := Parse(form.src)
				if err != nil {
					t.Fatalf("Parse(%q): %v", form.src, err)
				}
				if !reflect.DeepEqual(prog.Methods, subset) {
					t.Errorf("Program.Methods = %#v, want %#v", prog.Methods, subset)
				}
			})
		}
	}
}

// FuzzParseMethods pins the parser's invariants over arbitrary payloads:
// it must never panic, and every method it accepts must be one of the five
// supported names in canonical form. Running it with -fuzz explores spellings
// the table-driven tests did not think of.
func FuzzParseMethods(f *testing.F) {
	for _, seed := range []string{
		"GET", "get", "(GET, POST)", "(get,\n patch)", "()", "",
		"FETCH", "GET POST", "(GET", "GET)", `"GET"`, "(GET,,PUT)",
		"DELETE,PATCH,PUT,POST,GET",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, payload string) {
		methods, err := parseMethods(payload)
		if err != nil {
			if err.Error() == "" {
				t.Fatal("parseMethods returned an empty error message")
			}
			return
		}
		if len(methods) == 0 {
			t.Fatal("parseMethods succeeded with no methods")
		}
		for _, name := range methods {
			if !ast.IsHTTPMethod(name) {
				t.Errorf("parseMethods(%q) accepted invalid method %q", payload, name)
			}
			if strings.ToUpper(name) != name {
				t.Errorf("parseMethods(%q) returned non-canonical method %q", payload, name)
			}
		}
	})
}

func TestParseMethodsUnclosedOpeningParenthesis(t *testing.T) {
	// The scanner itself rejects a tag whose '(' is never closed (the '>'
	// would be swallowed by the parenthesis), so this branch is reached
	// only when parseMethods is called directly.
	if _, err := parseMethods("(GET"); err == nil || err.Error() != "<go:methods> parentheses must be balanced" {
		t.Errorf("parseMethods(\"(GET\") error = %v, want the balance error", err)
	}
}

func TestMethodsNodeLine(t *testing.T) {
	prog, err := Parse("<h1>x</h1>\n<go:methods (POST, PUT)/>")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	m, ok := prog.Nodes[1].(*ast.Methods)
	if !ok {
		t.Fatalf("node[1] = %T, want *ast.Methods", prog.Nodes[1])
	}
	if got := m.Line(); got != 2 {
		t.Errorf("Line() = %d, want 2", got)
	}
}
