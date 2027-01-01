package main

import (
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"testing"
)

func TestZeroFuncReturn(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want string
	}{
		{
			name: "paint callback",
			expr: "func(p *Painter) float32",
			want: "func(*Painter) float32 { return 0 }",
		},
		{
			name: "void callback",
			expr: "func()",
			want: "func() {}",
		},
		{
			name: "multi params and results",
			expr: "func(a, b int, opts ...string) (bool, string)",
			want: `func(int, int, ...string) (bool, string) { return false, "" }`,
		},
		{
			name: "internal node and context types",
			expr: "func(c *context, n *node) *node",
			want: "func(*Context, Element) Element { return Element{} }",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fs := token.NewFileSet()
			expr, err := parser.ParseExpr(tc.expr)
			if err != nil {
				t.Fatalf("ParseExpr(%q): %v", tc.expr, err)
			}
			got := zero(fs, expr)
			formatted, err := format.Source([]byte("package p\nvar _ = " + got + "\n"))
			if err != nil {
				t.Fatalf("format.Source(%q): %v", got, err)
			}
			wantFmt, err := format.Source([]byte("package p\nvar _ = " + tc.want + "\n"))
			if err != nil {
				t.Fatalf("format.Source want(%q): %v", tc.want, err)
			}
			if string(formatted) != string(wantFmt) {
				t.Fatalf("zero(%q) = %q, want %q", tc.expr, got, tc.want)
			}
		})
	}
}

func TestZeroReturnFuncMatchesSignature(t *testing.T) {
	fs := token.NewFileSet()
	src := "package ui\nfunc (n *node) PaintSpin(key any, period time.Duration) func(p *Painter) float32 { return nil }\n"
	f, err := parser.ParseFile(fs, "test.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn := f.Decls[0].(*ast.FuncDecl)
	got := zeroReturn(fs, fn.Type.Results)
	want := "return func(*Painter) float32 { return 0 }"
	if got != want {
		t.Fatalf("zeroReturn = %q, want %q", got, want)
	}
}
