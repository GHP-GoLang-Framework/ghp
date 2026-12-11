package parser

import (
	"fmt"
	"ghp/src/internal/ast"
	"strconv"
	"strings"
)

var tagKindNames = map[tagKind]string{
	tagNone:        "text",
	tagImport:      "<go:import/>",
	tagMethods:     "<go:methods/>",
	tagRequire:     "<go:require/>",
	tagStatement:   "<go/>",
	tagEcho:        "<go=/>",
	tagIf:          "<go:if/>",
	tagElse:        "<go:else/>",
	tagElif:        "<go:elif/>",
	tagSwitch:      "<go:switch/>",
	tagCase:        "<go:case/>",
	tagDefault:     "<go:default/>",
	tagFor:         "<go:for/>",
	tagCloseIf:     "<go:endif/>",
	tagCloseSwitch: "<go:endswitch/>",
	tagCloseFor:    "<go:endfor/>",
}

func (k tagKind) String() string {
	if name, ok := tagKindNames[k]; ok {
		return name
	}
	return "unknown tag"
}

// The stop sets parseNodes pauses on are shared instead of rebuilt per
// call: they are only ever read, and a <go:for>/<go:if>/<go:switch> in a
// deep tree would otherwise allocate one map each.
var (
	stopEndFor    = map[tagKind]bool{tagCloseFor: true}
	stopEndIf     = map[tagKind]bool{tagCloseIf: true}
	stopElifOrEnd = map[tagKind]bool{tagElif: true, tagElse: true, tagCloseIf: true}
	stopElseBody  = map[tagKind]bool{tagElif: true, tagCloseIf: true}
	stopEndSwitch = map[tagKind]bool{tagCase: true, tagDefault: true, tagCloseSwitch: true}
)

// parseNodes parses a sequence of nodes until EOF or one of the stop kinds
// is reached. The stop tag itself is consumed from the scanner but not
// turned into a node - it's returned to the caller instead, so callers
// like buildIf can tell a <go:else/> apart from a <go:endif/>. A nil stop
// map means "run to EOF" (used at the top level), in which case the
// returned token is always the zero tagToken.
func parseNodes(s *scanner, stop map[tagKind]bool) ([]ast.Node, tagToken, error) {
	var nodes []ast.Node

	for {
		if text, ok := s.nextText(); ok {
			nodes = append(nodes, text)
		}

		if s.eof() {
			return nodes, tagToken{}, nil
		}

		tok, err := s.nextTagToken()
		if err != nil {
			return nil, tagToken{}, err
		}

		if stop[tok.kind] {
			return nodes, tok, nil
		}

		built, err := buildNode(s, tok)
		if err != nil {
			return nil, tagToken{}, err
		}
		// A require expands to the whole tree of the required file, not
		// one node, so buildNode returns a slice and it is spliced here at
		// the tag's position.
		nodes = append(nodes, built...)
	}
}

// buildNode consumes the body (and any nested tags) belonging to tok and
// returns the finished nodes. tok has already been read from s; buildNode
// is responsible for reading everything up to and including tok's
// matching close tag, for tags that have one. Most tags yield one node;
// <go:require/> yields the whole tree of the required file.
func buildNode(s *scanner, tok tagToken) ([]ast.Node, error) {
	switch tok.kind {
	case tagImport:
		paths, err := parseImportPaths(tok.payload)
		if err != nil {
			return nil, &SyntaxError{Line: tok.line, Message: err.Error()}
		}
		return []ast.Node{ast.NewImport(paths, tok.line)}, nil

	case tagMethods:
		methods, err := parseMethods(tok.payload)
		if err != nil {
			return nil, &SyntaxError{Line: tok.line, Message: err.Error()}
		}
		return []ast.Node{ast.NewMethods(methods, tok.line)}, nil

	case tagRequire:
		return buildRequire(s, tok)

	case tagStatement:
		return []ast.Node{ast.NewStatement(tok.payload, tok.line)}, nil

	case tagEcho:
		// An empty <go= /> would generate fmt.Sprint() - valid Go that
		// renders an empty string, so the typo would go unnoticed.
		if tok.payload == "" {
			return nil, &SyntaxError{Line: tok.line, Message: "<go=> requires an expression"}
		}
		return []ast.Node{ast.NewEcho(tok.payload, tok.line)}, nil

	case tagIf:
		// Checked here, before the body is read, so the report points
		// at the <go:if> itself even when the body is what's broken.
		if tok.payload == "" {
			return nil, &SyntaxError{Line: tok.line, Message: "<go:if> requires a condition"}
		}
		node, err := buildIf(s, tok)
		if err != nil {
			return nil, err
		}
		return []ast.Node{node}, nil

	case tagSwitch:
		node, err := buildSwitch(s, tok)
		if err != nil {
			return nil, err
		}
		return []ast.Node{node}, nil

	case tagFor:
		// An empty <go:for/> compiles into `for {}` - an infinite loop
		// that builds clean and hangs the request, so it has to be
		// caught here.
		if tok.payload == "" {
			return nil, &SyntaxError{Line: tok.line, Message: "<go:for> requires a loop expression"}
		}
		body, close, err := parseNodes(s, stopEndFor)
		if err != nil {
			return nil, err
		}
		if close.kind == tagNone {
			return nil, &SyntaxError{Line: tok.line, Message: "<go:for> missing <go:endfor/>"}
		}
		if err := rejectPayload(close); err != nil {
			return nil, err
		}
		return []ast.Node{ast.NewFor(tok.payload, body, tok.line)}, nil

	default:
		return nil, &SyntaxError{Line: tok.line, Message: fmt.Sprintf("unexpected %s here", tok.kind)}
	}
}

// rejectPayload reports the tags that mean something only on their own -
// the closers <go:endif/>, <go:endfor/> and <go:endswitch/> - when one is
// written carrying a payload. It would otherwise be dropped on the floor
// without a word. <go:else/> has its own, more specific message in buildIf.
func rejectPayload(tok tagToken) error {
	if tok.payload == "" {
		return nil
	}
	return &SyntaxError{Line: tok.line, Message: fmt.Sprintf("%s does not take a payload", tok.kind)}
}

// buildIf handles a <go:if> that already had its head read (tok). It reads
// the "then" body up to <go:elif/>, <go:else/>, or <go:endif/>; when it
// stops at <go:elif/>, it collects the elif condition and body, then loops
// until a non-elif stop tag is reached.  Elifs, Else stay nil (not empty
// slices) when there are no <go:elif/> or <go:else/> tags respectively,
// matching ast.If's contract.
func buildIf(s *scanner, tok tagToken) (ast.Node, error) {
	then, close, err := parseNodes(s, stopElifOrEnd)
	if err != nil {
		return nil, err
	}
	if close.kind == tagNone {
		return nil, &SyntaxError{Line: tok.line, Message: "<go:if> missing <go:endif/>"}
	}

	var elifs []ast.ElseIf
	for close.kind == tagElif {
		if close.payload == "" {
			return nil, &SyntaxError{Line: close.line, Message: "<go:elif> requires a condition"}
		}
		elifBody, after, err := parseNodes(s, stopElifOrEnd)
		if err != nil {
			return nil, err
		}
		elifs = append(elifs, ast.ElseIf{Cond: close.payload, Body: elifBody, Line: close.line})
		close = after
	}

	if close.kind != tagElse && close.kind != tagCloseIf {
		return nil, &SyntaxError{Line: tok.line, Message: "<go:if> missing <go:endif/>"}
	}

	var els []ast.Node
	if close.kind == tagElse {
		if close.payload != "" {
			return nil, &SyntaxError{Line: close.line, Message: "<go:else> does not take a condition - chained else-if isn't supported, use nested <go:if> instead"}
		}

		// The else body stops on <go:endif/> like any other, but also
		// on <go:elif/>: a bare elif after the else is a real (and
		// otherwise silent) mistake - the condition would be dropped,
		// since the chain above is already closed - so it deserves its
		// own message instead of "unexpected <go:elif/> here".
		els, close, err = parseNodes(s, stopElseBody)
		if err != nil {
			return nil, err
		}
		if close.kind == tagElif {
			return nil, &SyntaxError{Line: close.line, Message: "<go:elif> must come before <go:else/>"}
		}
		if close.kind != tagCloseIf {
			return nil, &SyntaxError{Line: tok.line, Message: "<go:if> missing <go:endif/>"}
		}
	}

	if err := rejectPayload(close); err != nil {
		return nil, err
	}

	return ast.NewIf(tok.payload, then, elifs, els, tok.line), nil
}

// buildSwitch handles a <go:switch> that already had its head read (tok).
// Its body is a run of <go:case/>/<go:default/> blocks up to
// <go:endswitch/>; any text sitting directly between <go:switch> and the
// first case is rejected rather than dropped, since it has nowhere to
// live on the Switch node - a reader would see it in the .ghp and never
// in the page.
func buildSwitch(s *scanner, tok tagToken) (ast.Node, error) {
	sw := ast.NewSwitch(tok.payload, nil, nil, tok.line)

	before, next, err := parseNodes(s, stopEndSwitch)
	if err != nil {
		return nil, err
	}
	// An unterminated switch outranks anything the body may also be
	// missing, so the report stays on the absent <go:endswitch/>.
	if next.kind == tagNone {
		return nil, &SyntaxError{Line: tok.line, Message: "<go:switch> missing <go:endswitch/>"}
	}
	if hasContent(before) {
		// The line points at the <go:switch> rather than at the stray
		// content: a Text node reports the line it starts on, which
		// includes the newline left over from the tag above it.
		return nil, &SyntaxError{Line: tok.line, Message: "<go:switch> body must start with <go:case/> or <go:default/>"}
	}

	sawDefault := false
	for next.kind != tagCloseSwitch {
		switch next.kind {
		case tagCase:
			caseTok := next
			if caseTok.payload == "" {
				return nil, &SyntaxError{Line: caseTok.line, Message: "<go:case> requires at least one value"}
			}
			body, after, err := parseNodes(s, stopEndSwitch)
			if err != nil {
				return nil, err
			}
			sw.Cases = append(sw.Cases, ast.Case{Value: caseTok.payload, Body: body, Line: caseTok.line})
			next = after

		case tagDefault:
			if sawDefault {
				return nil, &SyntaxError{Line: next.line, Message: "duplicate <go:default>"}
			}
			sawDefault = true
			body, after, err := parseNodes(s, stopEndSwitch)
			if err != nil {
				return nil, err
			}
			sw.Default = body
			next = after

		default:
			return nil, &SyntaxError{Line: tok.line, Message: "<go:switch> missing <go:endswitch/>"}
		}
	}

	if err := rejectPayload(next); err != nil {
		return nil, err
	}
	return sw, nil
}

// hasContent reports whether nodes hold anything a reader of the page
// would actually see, skipping the whitespace-only Text nodes that are
// just the layout between two tags.
func hasContent(nodes []ast.Node) bool {
	for _, n := range nodes {
		if text, ok := n.(*ast.Text); ok && strings.TrimSpace(text.Value) == "" {
			continue
		}
		return true
	}
	return false
}

// splitItems breaks a parenthesized tag payload into its entries. Both
// <go:import> and <go:methods> use the same shape: one entry per line or
// comma-separated, optionally wrapped in a pair of parentheses.
func splitItems(payload string) []string {
	inner := strings.TrimSpace(payload)
	inner = strings.TrimPrefix(inner, "(")
	inner = strings.TrimSuffix(inner, ")")

	var items []string
	for _, item := range strings.FieldsFunc(inner, func(r rune) bool {
		return r == '\n' || r == ','
	}) {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// parseImportPaths splits a <go:import (...)/> payload into its individual
// paths. GHP mirrors Go's own import syntax: parentheses hold one path per
// line (or comma-separated), each optionally prefixed with an alias.
func parseImportPaths(payload string) ([]ast.ImportPath, error) {
	var paths []ast.ImportPath
	for _, item := range splitItems(payload) {
		var alias, path string
		switch fields := strings.Fields(item); len(fields) {
		case 1:
			path = fields[0]
		case 2:
			alias, path = fields[0], fields[1]
		default:
			// An item holding more than "alias path" is two imports
			// written on one line with nothing between them - reading
			// them as a single one would silently invent an alias out
			// of the first path, so it is reported instead.
			return nil, fmt.Errorf("<go:import> %s is not a single import path (use one path per line, or separate them with commas)", item)
		}

		if strings.ContainsAny(alias, `"'`) {
			return nil, fmt.Errorf("<go:import> alias %s cannot be quoted", alias)
		}

		paths = append(paths, ast.ImportPath{Alias: alias, Path: strings.Trim(path, `"`)})
	}

	if len(paths) == 0 {
		return nil, fmt.Errorf("empty <go:import>")
	}
	return paths, nil
}

// parseMethods splits a <go:methods .../> payload into method names. A lone
// name and a parenthesized list are both accepted; names are case-insensitive
// and normalized to the upper case net/http uses in a method pattern.
func parseMethods(payload string) ([]string, error) {
	inner := strings.TrimSpace(payload)
	open := strings.HasPrefix(inner, "(")
	closed := strings.HasSuffix(inner, ")")
	if open != closed {
		return nil, fmt.Errorf("<go:methods> parentheses must be balanced")
	}

	var methods []string
	for _, item := range splitItems(inner) {
		name := strings.ToUpper(item)
		if !ast.IsHTTPMethod(name) {
			return nil, fmt.Errorf("<go:methods> unsupported HTTP method %q (use GET, POST, PUT, PATCH or DELETE)", item)
		}
		methods = append(methods, name)
	}

	if len(methods) == 0 {
		return nil, fmt.Errorf("<go:methods> requires at least one HTTP method")
	}
	return methods, nil
}

// parseRequirePath reads the single quoted file path of a <go:require/>
// tag. strconv.Unquote handles both double-quoted and backquoted strings,
// and rejects anything after the closing quote, so "a" "b" is an error
// rather than a silently ignored second path.
func parseRequirePath(payload string) (string, error) {
	if payload == "" {
		return "", fmt.Errorf("<go:require> requires a quoted file path")
	}
	// Go's Unquote also accepts single-quoted rune literals; those are not
	// file paths, so only strings and raw strings are valid here.
	if payload[0] != '"' && payload[0] != '`' {
		return "", fmt.Errorf("<go:require> path %s must be a non-empty quoted string", payload)
	}
	path, err := strconv.Unquote(payload)
	if err != nil || path == "" {
		return "", fmt.Errorf("<go:require> path %s must be a non-empty quoted string", payload)
	}
	return path, nil
}

// buildRequire loads the required file and parses it with the same loader,
// so a required GHP file can require others in turn. The nodes come back
// spliced at this tag's position; the tag itself leaves no node behind.
func buildRequire(s *scanner, tok tagToken) ([]ast.Node, error) {
	path, err := parseRequirePath(tok.payload)
	if err != nil {
		return nil, &SyntaxError{Line: tok.line, Message: err.Error()}
	}
	if s.loader == nil {
		return nil, &SyntaxError{Line: tok.line, Message: "<go:require> needs a file loader (use ParseWith)"}
	}

	source, resolved, err := s.loader(s.from, path)
	if err != nil {
		return nil, &SyntaxError{Line: tok.line, Message: fmt.Sprintf("require %q", path), Err: err}
	}
	if resolved == "" {
		return nil, &SyntaxError{Line: tok.line, Message: fmt.Sprintf("require %q: loader returned an empty path", path)}
	}
	for _, frame := range s.chain {
		if frame.path == resolved {
			return nil, &SyntaxError{Line: tok.line, Message: "<go:require> cycle: " + cycleText(s.chain, resolved)}
		}
	}

	chain := make([]includeFrame, len(s.chain), len(s.chain)+1)
	copy(chain, s.chain)
	chain = append(chain, includeFrame{path: resolved, line: tok.line})
	included, _, err := parseNodes(newIncludeScanner(source, resolved, s.loader, chain), nil)
	if err != nil {
		return nil, withIncludeFile(err, resolved)
	}
	return included, nil
}

// cycleText renders the active chain as
// "index.ghp -> a.ghp:1 -> b.ghp:2 -> a.ghp", naming the require line that
// led to each file. The root frame has no line because it was never required.
func cycleText(chain []includeFrame, repeated string) string {
	parts := make([]string, 0, len(chain)+1)
	for _, frame := range chain {
		if frame.line == 0 {
			parts = append(parts, frame.path)
			continue
		}
		parts = append(parts, fmt.Sprintf("%s:%d", frame.path, frame.line))
	}
	parts = append(parts, repeated)
	return strings.Join(parts, " -> ")
}
