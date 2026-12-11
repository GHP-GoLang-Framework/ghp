// Package parser turns .ghp source text into the tree defined by
// internal/ast.
//
// Parser only understands the shape of the template - the <go...> tags and
// how they nest inside one another. It knows nothing about Go syntax:
// whatever text sits inside a tag is carried byte-for-byte, and
// only becomes a real compile error later, when the generated file is
// built with `go build`.
package parser

import (
	"errors"
	"fmt"

	"ghp/src/internal/ast"
)

// SourceLoader loads the source of a <go:require "path"/> tag. from is the
// canonical path of the file containing the tag (empty for the root page),
// so a loader can resolve relative paths against that file's directory. It
// returns the source and the canonical path of the loaded file, which is
// used for nested requires, cycle detection and error messages.
type SourceLoader func(from, path string) (source, resolved string, err error)

// includeFrame is one link in the active require chain: the file that was
// loaded and the line of the tag that loaded it.
type includeFrame struct {
	path string
	line int
}

// Parse reads a .ghp source with no file loader. Tags other than
// <go:require/> work exactly as in ParseWith; a require tag reports that it
// cannot be resolved without a loader. It returns the tree in source order,
// the packages the page needs (Program.Imports) and its HTTP methods
// (Program.Methods: GET when no <go:methods/> is declared).
func Parse(source string) (*ast.Program, error) {
	return ParseWith(source, "", nil)
}

// ParseWith is Parse with the file context needed to expand <go:require/>
// tags. Required sources are parsed with the same loader, so a required GHP
// file can require another one in turn. Their nodes are spliced into the
// tree at the position of the tag, before the rest of that file's nodes.
func ParseWith(source, from string, loader SourceLoader) (*ast.Program, error) {
	chain := []includeFrame{}
	if from != "" {
		chain = append(chain, includeFrame{path: from})
	}
	nodes, _, err := parseNodes(newIncludeScanner(source, from, loader, chain), nil)
	if err != nil {
		return nil, err
	}

	imports, err := ast.CollectImports(nodes)
	if err != nil {
		return nil, err
	}

	methods, err := ast.CollectMethods(nodes)
	if err != nil {
		return nil, err
	}

	return &ast.Program{Nodes: nodes, Imports: imports, Methods: methods}, nil
}

// SyntaxError reports a problem found while scanning the source, together
// with the 1-based line it occurred on - so callers can point back at the
// exact spot in the original .ghp file, not just print a generic message.
// File is set when the problem came from a required file; it stays empty
// for the page passed to ParseWith, preserving the usual "line N" form.
type SyntaxError struct {
	Line    int
	File    string
	Message string

	// Err is the underlying cause when the problem came from loading a
	// required file. It is carried, not flattened into Message, so each
	// include level can add its file without repeating the cause.
	Err error
}

func (e *SyntaxError) Error() string {
	msg := e.Message
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	if e.File != "" {
		return fmt.Sprintf("%s:%d: %s", e.File, e.Line, msg)
	}
	return fmt.Sprintf("line %d: %s", e.Line, msg)
}

func (e *SyntaxError) Unwrap() error { return e.Err }

// withIncludeFile attributes an error from a required file to that file,
// instead of leaving it looking like an error in the including page. Syntax
// errors carry their own line, so only the file name is added; other errors
// keep their own context and are wrapped with the file as the subject.
func withIncludeFile(err error, file string) error {
	var syntax *SyntaxError
	if errors.As(err, &syntax) {
		if syntax.File != "" {
			return err // already attributed by an inner include
		}
		annotated := *syntax
		annotated.File = file
		return &annotated
	}
	return fmt.Errorf("%s: %w", file, err)
}
