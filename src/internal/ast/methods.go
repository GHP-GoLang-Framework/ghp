package ast

import "fmt"

// Methods declares the HTTP methods a page is served for, from a
// <go:methods .../> tag. Values hold canonical upper-case method names in
// source order (e.g. ["GET", "POST"]). A declaration does not render code:
// it is collected into Program.Methods and used when routes are generated.
type Methods struct {
	Values []string
	line   int
}

func (n *Methods) Line() int { return n.line }
func (*Methods) node()       {}

var _ Node = (*Methods)(nil)

// NewMethods builds a Methods node that started on line.
func NewMethods(values []string, line int) *Methods {
	return &Methods{Values: values, line: line}
}

// DefaultMethods is the method set of a page without a <go:methods/> tag.
// A fresh slice is returned so callers cannot mutate what other pages see.
func DefaultMethods() []string { return []string{"GET"} }

// IsHTTPMethod reports whether name is one of the HTTP methods GHP can
// register on a route. Names are compared in upper case because that is the
// spelling net/http expects in a method pattern.
func IsHTTPMethod(name string) bool {
	switch name {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return true
	default:
		return false
	}
}

// CollectMethods returns the page's method set: the union, in source order,
// of every top-level <go:methods/> declaration, or GET when there is none.
// GET is never added automatically to a declared set, so a page that says
// <go:methods POST/> is served for POST alone.
//
// A <go:methods/> inside a <go:if>/<go:switch>/<go:for> body is an error:
// methods belong to the page, and silently ignoring the tag would leave a
// page unreachable instead of reporting the mistake.
func CollectMethods(nodes []Node) ([]string, error) {
	top := make(map[*Methods]bool)
	var declared []*Methods
	for _, n := range nodes {
		if m, ok := n.(*Methods); ok {
			top[m] = true
			declared = append(declared, m)
		}
	}

	var nested *Methods
	Walk(nodes, func(n Node) {
		if m, ok := n.(*Methods); ok && !top[m] && nested == nil {
			nested = m
		}
	})
	if nested != nil {
		return nil, fmt.Errorf("line %d: <go:methods> is not at the top level of the file - methods are declared once per page", nested.Line())
	}
	if len(declared) == 0 {
		return DefaultMethods(), nil
	}

	seen := make(map[string]bool)
	var methods []string
	for _, m := range declared {
		for _, name := range m.Values {
			if !seen[name] {
				seen[name] = true
				methods = append(methods, name)
			}
		}
	}
	return methods, nil
}
