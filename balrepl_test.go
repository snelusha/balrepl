package balrepl_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ballerina-nutcracker/ballerina/platform/pal"
	"github.com/ballerina-nutcracker/ballerina/platform/palnative"

	"github.com/snelusha/balrepl"
)

type repl struct {
	*testing.T
	*balrepl.Session
	out *bytes.Buffer
}

func newREPL(t *testing.T) repl {
	t.Helper()
	platform, cleanup := palnative.NewPlatform()
	cleanup()
	out := new(bytes.Buffer)
	platform.IO = pal.IO{Stdout: out.Write, Stderr: out.Write}
	s, err := balrepl.New(balrepl.WithPlatform(platform))
	if err != nil {
		t.Fatal(err)
	}
	return repl{t, s, out}
}

func (r repl) eval(inputs ...string) balrepl.Result {
	r.Helper()
	var result balrepl.Result
	for _, in := range inputs {
		var err error
		if result, err = r.Eval(r.Context(), balrepl.Source{Text: in}); err != nil {
			r.Fatalf("%s: %v", in, err)
		}
	}
	return result
}

func (r repl) want(input, want string) {
	r.Helper()
	if got := r.eval(input).String(); got != want {
		r.Errorf("%s = %s, want %s", input, got, want)
	}
}

func (r repl) compileError(input string) *balrepl.CompileError {
	r.Helper()
	_, err := r.Eval(r.Context(), balrepl.Source{Text: input})
	ce, ok := errors.AsType[*balrepl.CompileError](err)
	if !ok {
		r.Fatalf("%s: error = %v, want CompileError", input, err)
	}
	return ce
}

func (r repl) runtimeError(input string) *balrepl.RuntimeError {
	r.Helper()
	_, err := r.Eval(r.Context(), balrepl.Source{Text: input})
	re, ok := errors.AsType[*balrepl.RuntimeError](err)
	if !ok {
		r.Fatalf("%s: error = %v, want RuntimeError", input, err)
	}
	return re
}

func TestSession(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 20;", "function twice(int n) returns int {\n    return n * 2;\n}")
	r.want("twice(x) + 2", "42")
	r.eval("x += 1")
	r.want("x", "21")
}

func TestRedefine(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 1", `string x = "a"`)
	r.want("x", `"a"`)
	r.eval("function f() returns int => 1;", "function f() returns int => 2;")
	r.want("f()", "2")
	r.eval("int y = 1; int y = 2;")
	r.want("y", "2")
}

func TestRedefineSharedVariable(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 1", "function f() returns int { return x; }", "int x = 5")
	r.want("f()", "5")
	if got := r.compileError(`string x = "a"`).Error(); !strings.Contains(got, "conflicts with f") {
		t.Errorf("error = %q", got)
	}
	r.want("f()", "5")
}

func TestImport(t *testing.T) {
	r := newREPL(t)
	r.eval("import ballerina/io;")
	if res := r.eval(`io:println("hi")`); res.Value != nil || r.out.String() != "hi\n" {
		t.Errorf("Value = %v, output = %q", res.Value, r.out)
	}
	r.compileError("import ballerina/nope;")
	r.want("1", "1")
}

func TestMultipleItems(t *testing.T) {
	r := newREPL(t)
	r.want("int a = 1;\nfunction f() returns int => a;\nint b = f() + 1;\na + b", "3")
}

func TestAtomic(t *testing.T) {
	r := newREPL(t)
	r.eval("int[] l = [1]")
	if got := r.runtimeError("int a = 1;\nfunction g() { }\nl.push(2);\npanic error(\"boom\");").Error(); got != "boom" {
		t.Errorf("error = %q", got)
	}
	r.compileError("a")
	r.want("l", "[1]")
}

func TestCheckedError(t *testing.T) {
	r := newREPL(t)
	r.eval("function f() returns int|error => error(\"bad\");", "int x = 1")
	r.runtimeError("x = check f();")
	r.want("x", "1")
}

func TestStartedCode(t *testing.T) {
	r := newREPL(t)
	r.eval("function f() returns int => 7;", `function g() { panic error("boom"); }`)
	r.want("future<int> r = start f(); wait r", "7")
	if got := r.runtimeError("future<()> r = start g(); wait r").Error(); got != "boom" {
		t.Errorf("error = %q", got)
	}
}

func TestUncopyable(t *testing.T) {
	r := newREPL(t)
	r.eval("class C { int n = 3; function get() returns int => self.n; }")
	res := r.eval("C c = new; int n = c.get();")
	if len(res.Notices) != 1 || !strings.Contains(res.Notices[0], "c ") || !strings.Contains(res.Notices[0], "object") {
		t.Errorf("Notices = %q", res.Notices)
	}
	r.want("n", "3")
	r.compileError("c")
}

func TestDependentRedefinition(t *testing.T) {
	r := newREPL(t)
	r.eval("type P record {| int x; |};", "P p = {x: 1};")
	if got := r.compileError("type P record {| string y; |};").Error(); !strings.Contains(got, "conflicts with p") {
		t.Errorf("error = %q", got)
	}
	r.want("p.x", "1")
}

func TestVarKeepsType(t *testing.T) {
	r := newREPL(t)
	r.eval("function f() returns int|string => 5;", "var x = f();", `x = "a"`)
	r.want("x", `"a"`)
	r.eval("function g() returns record {| int a; string b?; |} => {a: 1};", "var p = g();", `p.b = "z"`)
	r.want("p", `{"a":1,"b":"z"}`)
	r.eval("var n = 5;", "n = 6")
	r.want("n", "6")
	if res := r.eval("var 'type = 5;"); len(res.Notices) != 0 {
		t.Errorf("Notices = %q", res.Notices)
	}
	r.want("'type", "5")
}

func TestVarFallback(t *testing.T) {
	r := newREPL(t)
	r.eval("type T record {| T? next; |};", "function f() returns T => {next: ()};")
	res := r.eval("var t = f();")
	if len(res.Notices) != 1 || !strings.Contains(res.Notices[0], "anydata") {
		t.Errorf("Notices = %q", res.Notices)
	}
	r.want("t", `{"next":()}`)
}

func TestFinal(t *testing.T) {
	r := newREPL(t)
	r.eval("final int x = 1;")
	r.compileError("x = 2")
	r.want("x", "1")
}

func TestErrorPosition(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 1")
	d := r.compileError("int a = 1;\nfunction f() { }\nint b = nope;").Diagnostics[0]
	if d.Line != 3 || d.Column != 9 {
		t.Errorf("diagnostic = %+v", d)
	}
}

func TestSyntaxErrorKeepsSession(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 1")
	r.compileError("this is not ballerina")
	r.compileError("int y;")
	r.want("x", "1")
}

func TestNeverCompletes(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 1")
	if got := r.runtimeError(`panic error("boom");`).Error(); got != "boom" {
		t.Errorf("error = %q", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := r.Eval(ctx, balrepl.Source{Text: "int y = 1; while true { }"}); !errors.Is(err, balrepl.ErrInterrupted) {
		t.Errorf("error = %v, want ErrInterrupted", err)
	}
	r.want("x", "1")
}

func TestReturn(t *testing.T) {
	r := newREPL(t)
	_, err := r.Eval(t.Context(), balrepl.Source{Text: "return;"})
	if err == nil {
		t.Error("return accepted")
	}
	r.want("1", "1")
}

func TestSnapshot(t *testing.T) {
	r := newREPL(t)
	r.eval("import ballerina/io;", "int x = 1", "function f() returns int => x;")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s := newREPL(t)
	if err := s.Restore(data); err != nil {
		t.Fatal(err)
	}
	s.want("io:println(\"hi\"); f() + x", "2")
	if err := s.Restore([]byte("{")); err == nil {
		t.Error("invalid snapshot accepted")
	}
	s.want("x", "1")
}

func TestReset(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 1")
	r.Reset()
	r.compileError("x")
}

func TestEmpty(t *testing.T) {
	r := newREPL(t)
	if res := r.eval("", "// nothing"); res.Value != nil || res.String() != "" {
		t.Errorf("result = %+v", res)
	}
}

func TestResultValue(t *testing.T) {
	r := newREPL(t)
	if res := r.eval("1 + 2"); res.Value != int64(3) {
		t.Errorf("result = %+v", res)
	}
}

func TestOptionalSemicolonAfterBrace(t *testing.T) {
	r := newREPL(t)
	r.eval("map<int> m = {a: 1}", "m = {b: 2}", "type P record {| int x; |}", "P p = {x: 1}", "function f() returns map<int> => {c: 3}")
	r.want("m", `{"b":2}`)
	r.want("p.x", "1")
	r.want("f()", `{"c":3}`)
}

func TestConst(t *testing.T) {
	r := newREPL(t)
	r.eval("const N = 5;", "const int M = 6;", "int x = 1")
	r.want("N + M", "11")
	r.want("x", "1")
	if d := r.compileError("const K = nope;").Diagnostics[0]; d.Line != 1 || d.Column != 11 {
		t.Errorf("diagnostic = %+v", d)
	}
}

func TestVariableNamedLikeParameter(t *testing.T) {
	r := newREPL(t)
	r.eval("int n = 5;", "function sq(int n) returns int => n * n;", "type User record { int n; };", "int n = 6;")
	r.want("sq(n)", "36")
	r.runtimeError(`panic error("boom");`)
	r.eval("int? age = 5;", "function birthday(int age) returns int => age + 1;", "if age is int { int y = age + 1; age = y; }")
	r.want("age", "6")
}

func TestNeverCompletesWithSharedVariable(t *testing.T) {
	r := newREPL(t)
	r.eval("int n = 5;", "function f() returns int => n;")
	r.runtimeError(`panic error("boom");`)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := r.Eval(ctx, balrepl.Source{Text: "while true { }"}); !errors.Is(err, balrepl.ErrInterrupted) {
		t.Errorf("error = %v, want ErrInterrupted", err)
	}
}

func TestForwardReferences(t *testing.T) {
	r := newREPL(t)
	r.eval(`import ballerina/io;
type A record { B b?; };
type B record { int x; };
function isEven(int n) returns boolean { return n == 0 || isOdd(n - 1); }
function isOdd(int n) returns boolean { return n != 0 && isEven(n - 1); }
function show() { io:println("shown"); }`)
	r.want("isEven(10)", "true")
	r.compileError("import ballerina/os; function bad() returns int { return true; }")
	r.want("isOdd(10)", "false")
}

func TestRuntimeTypeSurvives(t *testing.T) {
	r := newREPL(t)
	r.eval("type Dog record {| string name; |};", "type Cat record {| string name; |};", "type Pup record {| string name; int age; |};")
	r.eval("int[] xs = [1, 2];", "anydata a = xs;", "map<int> m = {k: 1};", "json j = m;", "map<anydata> nested = {xs: xs};")
	r.want("a is int[]", "true")
	r.want("j is map<int>", "true")
	r.want("nested[\"xs\"] is int[]", "true")
	r.eval("int[]|string[] u = <int[]>[];", "Dog|Pup pet = <Pup>{name: \"x\", age: 1};")
	r.want("u is int[]", "true")
	r.want("pet is Pup", "true")
}

func TestRedeclareThenCall(t *testing.T) {
	r := newREPL(t)
	r.eval("int x = 5;", "function p() returns int { return x; }")
	r.want("int x = 100; p()", "100")
}

func TestVarKeepsLiteralTypes(t *testing.T) {
	r := newREPL(t)
	r.eval(`type Color "red"|"blue";`, `function pick() returns Color => "red";`, `function paint(Color c) returns string => "painted " + c;`)
	r.eval("var c = pick();")
	r.want("paint(c)", `"painted red"`)
	r.eval(`type Shape record {| "circle" kind; 1|2 size; |};`, `function mk() returns Shape => {kind: "circle", size: 2};`, "var s = mk();", "Shape t = s;")
	r.want("t.size", "2")
}

func TestRedefineAcrossKinds(t *testing.T) {
	r := newREPL(t)
	r.eval("function f() returns int => 1;", "int f = 5;")
	r.want("f", "5")
	r.eval("function f() returns int => 2;")
	r.want("f()", "2")
	r.eval("int 'x = 1;", "int x = 2;")
	r.want("x", "2")
}

func TestVarEmptyList(t *testing.T) {
	r := newREPL(t)
	r.eval("var e = [];")
	r.want("e", "[]")
}
