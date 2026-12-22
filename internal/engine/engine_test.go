package engine

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ballerina-nutcracker/ballerina/platform/pal"
	"github.com/ballerina-nutcracker/ballerina/platform/palnative"
)

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func newTestEngine() (*Engine, *buffer) {
	platform, cleanup := palnative.NewPlatform()
	cleanup()
	out := new(buffer)
	platform.IO = pal.IO{Stdout: out.Write, Stderr: out.Write}
	return New(platform, nil), out
}

func program(before, user, after string) Source {
	head := before + "public function balrepl_run() returns (any|error)[]|error {\n"
	return Source{
		Text:     head + user + "\n" + after + "}\n",
		Input:    user,
		Segments: []Segment{{Start: len(head), End: len(head) + len(user)}},
	}
}

func TestRunReturns(t *testing.T) {
	e, _ := newTestEngine()
	out, err := e.Run(t.Context(), program("", "int|string x = 6;", "return [(), x];\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Values) != 2 || out.Values[0] != nil || out.Values[1] != int64(6) {
		t.Errorf("Values = %v", out.Values)
	}
	if _, ok := out.Locals["x"]; !ok {
		t.Errorf("Locals = %v, want x", out.Locals)
	}
}

func TestRunOutput(t *testing.T) {
	e, out := newTestEngine()
	if _, err := e.Run(t.Context(), program("import ballerina/io;\n", `io:println("hi");`, "return [];\n")); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hi\n" {
		t.Errorf("output = %q", out)
	}
}

func TestCompileErrorPosition(t *testing.T) {
	e, _ := newTestEngine()
	_, err := e.Run(t.Context(), program("", "int x = 1;\nx = nope;", "return [x];\n"))
	ce, ok := errors.AsType[*CompileError](err)
	if !ok {
		t.Fatalf("error = %v, want CompileError", err)
	}
	d := ce.Diagnostics[0]
	if d.Line != 2 || d.Column != 5 || !strings.Contains(d.Message, "nope") {
		t.Errorf("diagnostic = %+v", d)
	}
}

func TestCompileErrorOwner(t *testing.T) {
	e, _ := newTestEngine()
	src := program("", "int x = nope;", "return [x];\n")
	src.Segments[0].Owner = "x"
	_, err := e.Run(t.Context(), src)
	ce, ok := errors.AsType[*CompileError](err)
	if !ok {
		t.Fatalf("error = %v, want CompileError", err)
	}
	if d := ce.Diagnostics[0]; d.Line != 0 || !strings.HasPrefix(d.Message, "conflicts with x: ") {
		t.Errorf("diagnostic = %+v", d)
	}
}

func TestRuntimeError(t *testing.T) {
	e, _ := newTestEngine()
	for name, src := range map[string]Source{
		"panic": program("function f() { panic error(\"boom\"); }\n", "f();", "return [];\n"),
		"check": program("function f() returns error? { return error(\"boom\"); }\n", "check f();", "return [];\n"),
	} {
		_, err := e.Run(t.Context(), src)
		re, ok := errors.AsType[*RuntimeError](err)
		if !ok {
			t.Errorf("%s: error = %v, want RuntimeError", name, err)
			continue
		}
		if re.Value.Message != "boom" || strings.Contains(re.Error(), " at ") {
			t.Errorf("%s: %q", name, re)
		}
	}
}

func TestInterrupt(t *testing.T) {
	e, out := newTestEngine()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := e.Run(ctx, program("import ballerina/io;\n", `while true { io:println("x"); }`, ""))
		done <- err
	}()
	for out.String() == "" {
		select {
		case err := <-done:
			t.Fatalf("stopped early: %v", err)
		default:
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, ErrInterrupted) {
		t.Fatalf("error = %v, want ErrInterrupted", err)
	}
	before := len(out.String())
	time.Sleep(100 * time.Millisecond)
	if after := len(out.String()); after != before {
		t.Errorf("output grew from %d to %d after the interrupt", before, after)
	}
}

func TestCheck(t *testing.T) {
	e, _ := newTestEngine()
	if err := e.Check(Source{Text: "import ballerina/io;\n"}); err != nil {
		t.Errorf("unused import: %v", err)
	}
	if err := e.Check(Source{Text: "import ballerina/nope;\n"}); err == nil {
		t.Error("unknown import accepted")
	}
}
