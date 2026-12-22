package syntax

import (
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	type want struct {
		kind Kind
		name string
		typ  string
	}
	tests := []struct {
		src  string
		want []want
	}{
		{"", nil},
		{"// only a comment", nil},
		{"import ballerina/io;", []want{{Import, "io", ""}}},
		{"import ballerina/lang.runtime;", []want{{Import, "runtime", ""}}},
		{"import ballerina/lang.runtime as rt;", []want{{Import, "rt", ""}}},
		{"int x = 20", []want{{Variable, "x", "int"}}},
		{"int x = 20;", []want{{Variable, "x", "int"}}},
		{"int x = 20 // twenty", []want{{Variable, "x", "int"}}},
		{"map<int[]> m = {a: [1]};", []want{{Variable, "m", "map<int[]>"}}},
		{"record {| int x; |} r = {x: 1};", []want{{Variable, "r", "record {| int x; |}"}}},
		{"final var y = 1;", []want{{Variable, "y", "var"}}},
		{"x = 5;", []want{{Statement, "", ""}}},
		{"x += 1", []want{{Statement, "", ""}}},
		{"_ = f();", []want{{Statement, "", ""}}},
		{"if a { } else { }", []want{{Statement, "", ""}}},
		{"while true { }", []want{{Statement, "", ""}}},
		{"twice(x) + 2", []want{{Expression, "", ""}}},
		{`io:println("a;}")`, []want{{Expression, "", ""}}},
		{"c->get();", []want{{Expression, "", ""}}},
		{"check f()", []want{{Expression, "", ""}}},
		{"{a: 1}", []want{{Expression, "", ""}}},
		{"function f() returns int => 1;", []want{{Declaration, "f", ""}}},
		{"function f() returns int => 1", []want{{Declaration, "f", ""}}},
		{"type P record {| int x; |};", []want{{Declaration, "P", ""}}},
		{"class C { }", []want{{Declaration, "C", ""}}},
		{"const N = 1;", []want{{Declaration, "N", ""}}},
		{"enum E { A }", []want{{Declaration, "E", ""}}},
		{"int a = 1; int b = a; a + b", []want{{Variable, "a", "int"}, {Variable, "b", "int"}, {Expression, "", ""}}},
		{"function f() { }\nint x = 1;\nf();", []want{{Declaration, "f", ""}, {Variable, "x", "int"}, {Expression, "", ""}}},
		{"if a { }\n[1, 2]", []want{{Statement, "", ""}, {Expression, "", ""}}},
		{"a.x = 5;", []want{{Statement, "", ""}}},
		{"a[0] = 5;", []want{{Statement, "", ""}}},
		{"x >>= 1;", []want{{Statement, "", ""}}},
		{"panic error(\"a\");", []want{{Statement, "", ""}}},
		{"a >= b", []want{{Expression, "", ""}}},
		{"a == b", []want{{Expression, "", ""}}},
		{"a != b", []want{{Expression, "", ""}}},
		{"a is int", []want{{Expression, "", ""}}},
		{"let int a = 1 in a", []want{{Expression, "", ""}}},
		{"from int i in l let int j = i select j", []want{{Expression, "", ""}}},
		{"function (int a) returns int => a", []want{{Expression, "", ""}}},
		{"function (int) returns int f = g;", []want{{Variable, "f", "function (int) returns int"}}},
		{"int|string? v = ();", []want{{Variable, "v", "int|string?"}}},
		{"http:Client c = check new (\"u\");", []want{{Variable, "c", "http:Client"}}},
		{"json j = check c->get(\"/\");", []want{{Variable, "j", "json"}}},
		{"future<()> r = start f(); wait r", []want{{Variable, "r", "future<()>"}, {Expression, "", ""}}},
		{"isolated function f() { }", []want{{Declaration, "f", ""}}},
		{"service class C { }", []want{{Declaration, "C", ""}}},
		{"# Doubles n.\nfunction f(int n) returns int => n * 2;", []want{{Declaration, "f", ""}}},
		{"this is not ballerina", []want{{Statement, "", ""}}},
	}
	for _, tt := range tests {
		items, err := Split(tt.src)
		if err != nil {
			t.Errorf("Split(%q): %v", tt.src, err)
			continue
		}
		var got []want
		for _, it := range items {
			got = append(got, want{it.Kind, it.Name, it.Type})
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Split(%q) = %v, want %v", tt.src, got, tt.want)
		}
	}
}

func TestSplitTextAndOffset(t *testing.T) {
	src := "  int x = 1 // one\n"
	items, err := Split(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := items[0]; got.Text != "int x = 1;" || got.Offset != 2 {
		t.Errorf("got %q at %d", got.Text, got.Offset)
	}

	items, err = Split("int a = 1;\nf(a);")
	if err != nil {
		t.Fatal(err)
	}
	if got := items[1]; got.Text != "f(a)" || got.Offset != 11 {
		t.Errorf("got %q at %d", got.Text, got.Offset)
	}
}

func TestSplitFinal(t *testing.T) {
	items, err := Split("final int x = 1; int y = 2;")
	if err != nil {
		t.Fatal(err)
	}
	if !items[0].Final || items[1].Final {
		t.Errorf("Final = %v, %v; want true, false", items[0].Final, items[1].Final)
	}
}

func TestSplitRejects(t *testing.T) {
	for src, want := range map[string]string{
		"int x;":                          "needs an initial value",
		"service / on l { }":              "not supported",
		"listener L l = new;":             "not supported",
		"public function main() { }":      "main",
		"function init() { }":             "init",
		"int balrepl_x = 1;":              "reserved",
		"function balrepl_run() { }":      "reserved",
		"int a = 1; service / on l { }":   "not supported",
		"var [a, b] = f();":               "not supported",
		"import ballerina/io as balrepl_": "reserved",
	} {
		_, err := Split(src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Split(%q) error = %v, want %q", src, err, want)
		}
	}
}

func TestIncomplete(t *testing.T) {
	for src, want := range map[string]bool{
		"function f() {":                true,
		"[1,":                           true,
		"string `a":                     true,
		"string `a ${":                  true,
		"x +":                           true,
		"int y =":                       true,
		"function f() returns int":      true,
		"function f() returns int =>":   true,
		"class C":                       true,
		"if x > 1":                      true,
		"# Doubles n.":                  true,
		"":                              false,
		"x + 1":                         false,
		`"{"`:                           false,
		`"\"{"`:                         false,
		"// {":                          false,
		"int y = 1":                     false,
		"string `${x}`":                 false,
		"string `{`":                    false,
		")":                             false,
		"function f() { }":              false,
		"function f() returns int => 1": false,
	} {
		if got := Incomplete(src); got != want {
			t.Errorf("Incomplete(%q) = %v", src, got)
		}
	}
}

func TestFreeNames(t *testing.T) {
	for src, want := range map[string]bool{
		"function f() returns int => x;":                                    true,
		"function f() returns int => 'x;":                                   true,
		"function f() { x += 1; }":                                          true,
		"function f() { g(...x); }":                                         true,
		"function f() returns map<int> => {x};":                             true,
		"function f() returns map<int> => {a: x};":                          true,
		"function f() returns string => string `${x}`;":                     true,
		"function f() { int y = x; { int x = 1; } }":                        true,
		"function f() { { int x = 1; } int y = x; }":                        true,
		"class C { function f() returns int => x; }":                        true,
		"function f() { var g = function (int x) returns int => x; g(x); }": true,
		"function f(int x) returns int => x;":                               false,
		"function f(int... x) returns int => x[0];":                         false,
		"function f() { int x = 1; x += 1; }":                               false,
		"function f() { foreach int x in l { g(x); } }":                     false,
		"function f() { var g = x => x + 1; }":                              false,
		"function f() returns int[] => from int x in l select x;":           false,
		"type User record { int x; };":                                      false,
		"function f(User u) returns int => u.x;":                            false,
		"function f() returns map<int> => {x: 1};":                          false,
		"function f() { g(x = 1); }":                                        false,
		"class C { int x = 1; function f() returns int => self.x; }":        false,
		"// x\nfunction f() returns string => \"x\";":                       false,
	} {
		names, ok := FreeNames(src)
		if !ok || names["x"] != want {
			t.Errorf("FreeNames(%q) = %v, %v", src, names, ok)
		}
	}
}

func TestPrefixes(t *testing.T) {
	got, ok := Prefixes("function f(http:Client c) { io:println({time: \"os:x\"}); }")
	if !ok || !got["http"] || !got["io"] || got["time"] || got["os"] {
		t.Errorf("Prefixes = %v, %v", got, ok)
	}
	if _, ok := Prefixes("function f( {"); ok {
		t.Error("Prefixes accepted invalid source")
	}
}
