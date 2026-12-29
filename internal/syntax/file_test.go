package syntax

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSplitFile(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		{"", nil},
		{"// only a comment", nil},
		{"import ballerina/io;\nint x = 1;", []string{"io", "x"}},
		{"int a = 1;\nint b = 2;\nint c = 3;", []string{"a", "b", "c"}},
		{"int x = twice(2);\nfunction twice(int n) returns int { return n * 2; }", []string{"twice", "x"}},
		{"function getX() returns int { return x; }\nint x = 5;", []string{"x", "getX"}},
		{"function a() returns int { return b(); }\nint y = 1;\nfunction b() returns int { return y; }", []string{"y", "b", "a"}},
		{"P p = {a: 1};\ntype P record {| int a; |};", []string{"P", "p"}},
		{"Color c = RED;\nenum Color { RED }", []string{"Color", "c"}},
		{
			"function even(int n) returns boolean { return n == 0 || odd(n - 1); }\nint z = 1;\n" +
				"function odd(int n) returns boolean { return n != 0 && even(n - 1); }",
			[]string{"even", "odd", "z"},
		},
	}
	for _, tt := range tests {
		items, skipped, err := SplitFile(tt.src)
		if err != nil || skipped {
			t.Errorf("%q: skipped = %v, err = %v", tt.src, skipped, err)
			continue
		}
		var got []string
		for _, item := range items {
			got = append(got, item.Name)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.src, got, tt.want)
		}
	}
}

func TestSplitFileItems(t *testing.T) {
	tests := map[string]Item{
		"public int p = 1;":          {Kind: Variable, Name: "p", Type: "int", Text: "int p = 1;", Offset: 7},
		"final int q = 1;":           {Kind: Variable, Name: "q", Type: "int", Final: true, Text: "final int q = 1;"},
		"# Doc\npublic const N = 3;": {Kind: Declaration, Name: "N", Text: "public const N = 3;", Offset: 6},
	}
	for src, want := range tests {
		items, _, err := SplitFile(src)
		if err != nil || !slices.Equal(items, []Item{want}) {
			t.Errorf("%q: got %+v, err = %v, want %+v", src, items, err, want)
		}
	}
}

func TestSplitFileMain(t *testing.T) {
	items, skipped, err := SplitFile("function f() { }\npublic function main() { }")
	if err != nil || !skipped || len(items) != 1 || items[0].Name != "f" {
		t.Errorf("got %+v, skipped = %v, err = %v", items, skipped, err)
	}
}

func TestSplitFileErrors(t *testing.T) {
	const before = "int ok = 1;\n"
	for src, want := range map[string]string{
		"function init() { }":           "init",
		"service / on l { }":            "services are not supported",
		"listener L l = new;":           "listeners are not supported",
		"configurable int port = 8080;": "configurable variables are not supported",
		"int x;":                        "needs an initial value",
		"[int, int] [a, b] = [1, 2];":   "destructuring",
		"int balrepl_x = 1;":            "reserved",
		"int ok = 2;":                   "ok is already declared",
	} {
		_, _, err := SplitFile(before + src)
		e, ok := errors.AsType[*Error](err)
		if !ok || e.Offset != len(before) || !strings.Contains(e.Message, want) {
			t.Errorf("%q: error = %#v, want %q at %d", src, err, want, len(before))
		}
	}
	for src, offset := range map[string]int{
		"enum E { A }\nint A = 5;":        13,
		"int A = 5;\nenum E { A }":        20,
		"enum E { A }\nenum F { B, A }":   25,
		"enum E { A }\nfunction 'A() { }": 13,
	} {
		_, _, err := SplitFile(src)
		e, ok := errors.AsType[*Error](err)
		if !ok || e.Offset != offset || e.Message != "A is already declared" {
			t.Errorf("%q: error = %#v, want a duplicate at %d", src, err, offset)
		}
	}
	for _, src := range []string{"foo();", "function f( {\n}"} {
		if _, _, err := SplitFile(src); !errors.Is(err, ErrSyntax) {
			t.Errorf("%q: error = %v, want ErrSyntax", src, err)
		}
	}
}
