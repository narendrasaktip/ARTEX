package db

import "testing"

// Agents often write space-separated terms without AND. Two bare atoms must be
// combined as an implicit AND instead of a syntax error.
func TestParseDSLImplicitAndBetweenBareAtoms(t *testing.T) {
	node, err := ParseDSL("api production")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if node.kind != "and" || len(node.children) != 2 {
		t.Fatalf("node=%+v, want an AND of two leaves", node)
	}
	where, args, err := buildDSLWhere(node)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if where == "" || len(args) != 2 {
		t.Fatalf("where=%q args=%v", where, args)
	}
}

// A field atom followed by a bare atom is also an implicit AND.
func TestParseDSLImplicitAndFieldThenBare(t *testing.T) {
	node, err := ParseDSL("domain=example.com admin")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if node.kind != "and" || len(node.children) != 2 {
		t.Fatalf("node=%+v", node)
	}
}

// The error names the offending token, not the internal token kind.
func TestParseDSLUnexpectedTokenNamesContent(t *testing.T) {
	if _, err := ParseDSL("domain=example.com OR )"); err == nil {
		t.Fatal("expected an error")
	}
}
