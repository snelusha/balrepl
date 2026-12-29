package engine

import (
	"strings"
	"testing"

	"github.com/ballerina-nutcracker/ballerina/values"
	"github.com/snelusha/balrepl/internal/syntax"
)

func evalItems(t *testing.T, e *Engine, st State, src string) (*Output, Program) {
	t.Helper()
	items, err := syntax.Split(src)
	if err != nil {
		t.Fatal(err)
	}
	p := Render(st, src, items, true)
	out, err := e.Run(t.Context(), p.Source)
	if err != nil {
		t.Fatalf("%s: %v\n%s", src, err, p.Text)
	}
	return out, p
}

func balString(v values.BalValue) string { return values.BalString(v, map[uintptr]bool{}) }

func TestRoundTrip(t *testing.T) {
	e, _ := newTestEngine()
	for _, tt := range []struct{ typ, value string }{
		{"int", "-9223372036854775808"},
		{"float", "1e300"},
		{"float", "float:NaN"},
		{"float", "-float:Infinity"},
		{"decimal", "1E+30d"},
		{"decimal", "0.10d"},
		{"string", `"a\"}\\{ \u{1F600}\n"`},
		{"string", `"${x} // é"`},
		{"byte[]", "[1, 255]"},
		{"json", `{"a": [1, 2.5, 1.5d, (), true], "b c": {}}`},
		{"xml", "xml `<a b=\"1\">t &amp; u</a>`"},
		{"xml", "xml `<a/><!-- c --><?p d?>text`"},
		{"xml", "xml ``"},
		{"xml", "xml `${\"`$\"}{x}`"},
		{"xml:Element", "xml `<a/>`"},
		{"xml:Comment", "xml `<!-- c -->`"},
		{"map<anydata>", "{x: xml `<a/>`, n: ()}"},
		{"readonly & int[]", "[1, 2]"},
		{"record {| int a; string b?; |}", "{a: 1}"},
		{"[int, string...]", `[1, "a", "b"]`},
	} {
		out, _ := evalItems(t, e, State{}, tt.typ+" x = "+tt.value+";")
		x := Var{Name: "x", Type: tt.typ}
		if err := x.SetValue(out.TypeCtx, out.Locals["x"], out.Values[1]); err != nil {
			t.Errorf("SetValue(%s): %v", tt.value, err)
			continue
		}
		again, _ := evalItems(t, e, State{Vars: []Var{x}}, "x")
		if got, want := balString(again.Values[1]), balString(out.Values[1]); got != want {
			t.Errorf("%s: got %s, want %s", tt.value, got, want)
		}
	}
}

func TestLiteralRejects(t *testing.T) {
	e, _ := newTestEngine()
	st := State{Decls: []NamedSource{{Name: "C", Text: "class C { }"}}}
	for src, want := range map[string]string{
		"C x = new;": "object",
		"function () returns int x = function () returns int => 1;": "function",
		"error x = error(\"e\");":                                   "error",
		"any[] x = [new C()];":                                      "object",
		"map<anydata> x = {}; x[\"self\"] = x;":                     "cyclic",
	} {
		out, _ := evalItems(t, e, st, src)
		x := Var{Name: "x"}
		if err := x.SetValue(out.TypeCtx, out.Locals["x"], out.Values[1]); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", src, err, want)
		}
	}
}

func TestTypeSource(t *testing.T) {
	e, _ := newTestEngine()
	for typ, want := range map[string]string{
		"int":                                    "int",
		"int|string":                             "int|string",
		"string?":                                "()|string",
		"int[]":                                  "int[]",
		"(int|string)[]":                         "(int|string)[]",
		"byte":                                   "byte",
		"[int, string...]":                       "[int, string...]",
		"int[2]":                                 "[int, int]",
		"map<float>":                             "map<float>",
		"json":                                   "json",
		"anydata":                                "anydata",
		"int|error":                              "int|error",
		"xml":                                    "xml",
		"record {| int x; string? s; int o?; |}": "record {| int 'o?; ()|string 's; int 'x; |}",
	} {
		st := State{Decls: []NamedSource{{Name: "f", Text: "function f(" + typ + " v) returns " + typ + " => v;"}}}
		src := "var x = f(" + sample(typ) + ");"
		out, _ := evalItems(t, e, st, src)
		got, ok := TypeSource(out.TypeCtx, out.Locals["x"])
		if !ok || got != want {
			t.Errorf("TypeSource(%s) = %q, %v; want %q", typ, got, ok, want)
			continue
		}
		evalItems(t, e, st, got+" x = "+sample(typ)+"; x = f(x);")
	}
	out, _ := evalItems(t, e, State{}, "var x = 5;")
	if got, ok := TypeSource(out.TypeCtx, out.Locals["x"]); !ok || got != "int" {
		t.Errorf("literal: TypeSource = %q, %v", got, ok)
	}
}

func sample(typ string) string {
	switch {
	case strings.HasPrefix(typ, "record"):
		return "{x: 1, s: ()}"
	case strings.HasPrefix(typ, "map"):
		return "{}"
	case strings.HasSuffix(typ, "[2]"):
		return "[1, 2]"
	case strings.HasPrefix(typ, "["):
		return "[1]"
	case strings.HasSuffix(typ, "[]"):
		return "[]"
	case typ == "string?":
		return `"a"`
	case typ == "xml":
		return "xml `<a/>`"
	}
	return "5"
}

func TestTypeSourceRejects(t *testing.T) {
	e, _ := newTestEngine()
	for _, decl := range []string{
		"function f() returns T => {next: ()}; type T record {| T? next; |};",
		"function f() returns readonly & int[] => [1];",
		"function f() returns C => new; class C { }",
	} {
		out, _ := evalItems(t, e, State{}, decl+" var x = f();")
		if got, ok := TypeSource(out.TypeCtx, out.Locals["x"]); ok {
			t.Errorf("%s: rendered as %q", decl, got)
		}
	}
}

func TestNarrowing(t *testing.T) {
	e, _ := newTestEngine()
	st := State{Vars: []Var{{Name: "v", Type: "int|string", Literal: "5"}}}
	out, p := evalItems(t, e, st, "if v is int { v = v + 1; }")
	if len(p.Names) != 1 || p.Names[0] != "v" || out.Values[1] != int64(6) {
		t.Errorf("Names = %v, Values = %v", p.Names, out.Values)
	}
}

func TestVariableVisibleInFunction(t *testing.T) {
	e, _ := newTestEngine()
	st := State{
		Decls: []NamedSource{{Name: "f", Text: "function f() returns int { v += 1; return v; }"}},
		Vars:  []Var{{Name: "v", Type: "int", Literal: "5"}},
	}
	out, _ := evalItems(t, e, st, "f()")
	if out.Values[0] != int64(6) || out.Values[1] != int64(6) {
		t.Errorf("Values = %v", out.Values)
	}
}

func TestRenderImports(t *testing.T) {
	e, out := newTestEngine()
	st := State{Imports: []NamedSource{{Name: "io", Text: "import ballerina/io;"}, {Name: "os", Text: "import ballerina/os;"}}}
	evalItems(t, e, st, `io:println("os:x")`)
	if out.String() != "os:x\n" {
		t.Errorf("output = %q", out)
	}
}

func TestRenderUnusedExpressions(t *testing.T) {
	e, _ := newTestEngine()
	out, _ := evalItems(t, e, State{}, "1 + 1; 2 + 2")
	if out.Values[0] != int64(4) {
		t.Errorf("Values = %v", out.Values)
	}
}
