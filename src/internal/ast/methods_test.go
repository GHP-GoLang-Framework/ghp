package ast

import (
	"reflect"
	"testing"
)

func TestCollectMethods(t *testing.T) {
	tests := []struct {
		name    string
		nodes   []Node
		want    []string
		wantErr string
	}{
		{
			name:  "no declaration defaults to GET",
			nodes: []Node{NewText("hello", 1)},
			want:  []string{"GET"},
		},
		{
			name:  "single method is used as-is",
			nodes: []Node{NewMethods([]string{"POST"}, 1), NewText("hello", 2)},
			want:  []string{"POST"},
		},
		{
			name:  "declared list has no automatic GET",
			nodes: []Node{NewMethods([]string{"POST", "DELETE"}, 1)},
			want:  []string{"POST", "DELETE"},
		},
		{
			name:  "several tags merge in source order without duplicates",
			nodes: []Node{NewMethods([]string{"GET", "POST"}, 1), NewMethods([]string{"POST", "DELETE"}, 2)},
			want:  []string{"GET", "POST", "DELETE"},
		},
		{
			name:    "nested in an if body is rejected",
			nodes:   []Node{NewIf("a", []Node{NewMethods([]string{"POST"}, 2)}, nil, nil, 1)},
			wantErr: "line 2: <go:methods> is not at the top level of the file - methods are declared once per page",
		},
		{
			name:    "nested in a switch case is rejected",
			nodes:   []Node{NewSwitch("v", []Case{{Value: "1", Body: []Node{NewMethods([]string{"PUT"}, 3)}}}, nil, 1)},
			wantErr: "line 3: <go:methods> is not at the top level of the file - methods are declared once per page",
		},
		{
			name:    "nested in a for body is rejected",
			nodes:   []Node{NewFor("i := range xs", []Node{NewMethods([]string{"PATCH"}, 4)}, 1)},
			wantErr: "line 4: <go:methods> is not at the top level of the file - methods are declared once per page",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CollectMethods(tt.nodes)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("CollectMethods() = nil error, want %q", tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Errorf("CollectMethods() error = %q, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CollectMethods(): %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CollectMethods() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestIsHTTPMethod(t *testing.T) {
	for _, name := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		if !IsHTTPMethod(name) {
			t.Errorf("IsHTTPMethod(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "get", "HEAD", "OPTIONS", "FETCH", "GET POST"} {
		if IsHTTPMethod(name) {
			t.Errorf("IsHTTPMethod(%q) = true, want false", name)
		}
	}
}

func TestDefaultMethodsIsIndependent(t *testing.T) {
	first := DefaultMethods()
	first[0] = "POST"
	if got := DefaultMethods(); !reflect.DeepEqual(got, []string{"GET"}) {
		t.Errorf("DefaultMethods() after mutation = %#v, want [GET]", got)
	}
}

func TestNewMethodsLine(t *testing.T) {
	m := NewMethods([]string{"GET"}, 7)
	if got := m.Line(); got != 7 {
		t.Errorf("Line() = %d, want 7", got)
	}
	m.node()
}
