package worker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/snelusha/balrepl"
)

const childEnv = "BALREPL_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		if err := Serve(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func newTestClient(t *testing.T) (*Client, *bytes.Buffer) {
	out := new(bytes.Buffer)
	c := NewClient(func() *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), childEnv+"=1")
		return cmd
	}, out, out)
	t.Cleanup(c.Close)
	return c, out
}

func eval(t *testing.T, c *Client, text string) Reply {
	t.Helper()
	reply, err := c.Eval(t.Context(), balrepl.Source{Text: text})
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return reply
}

func TestEval(t *testing.T) {
	c, out := newTestClient(t)
	eval(t, c, "int x = 2;")
	if r := eval(t, c, "x * 3"); r.Text != "6" || !r.HasValue {
		t.Errorf("reply = %+v", r)
	}
	eval(t, c, "import ballerina/io;")
	if r := eval(t, c, `io:println("hi")`); r.HasValue || out.String() != "hi\n" {
		t.Errorf("reply = %+v, output = %q", r, out)
	}
}

func TestInterruptKills(t *testing.T) {
	c, _ := newTestClient(t)
	eval(t, c, "int x = 2;")
	child := c.child.cmd
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := c.Eval(ctx, balrepl.Source{Text: "while true { }"}); !errors.Is(err, balrepl.ErrInterrupted) {
		t.Fatalf("error = %v, want ErrInterrupted", err)
	}
	if child.ProcessState == nil {
		t.Error("child process still running")
	}
	if r := eval(t, c, "x"); r.Text != "2" {
		t.Errorf("x = %s", r.Text)
	}
}

func TestStartedProgramsReceiveInterrupts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a Unix shell")
	}
	c, _ := newTestClient(t)
	eval(t, c, "import ballerina/os;")
	r := eval(t, c, `os:Process p = check os:exec({value: "sh", arguments: ["-c", "kill -INT $$; exit 0"]}); check p.waitForExit()`)
	if !r.HasValue || r.Text == "0" {
		t.Errorf("exit code = %q, want the program to be interrupted", r.Text)
	}
}

func TestCrashRestarts(t *testing.T) {
	c, _ := newTestClient(t)
	eval(t, c, "int x = 2;")
	if err := c.child.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, err := c.Eval(t.Context(), balrepl.Source{Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "stopped unexpectedly") {
		t.Errorf("error = %v", err)
	}
	if r := eval(t, c, "x"); r.Text != "2" {
		t.Errorf("x = %s", r.Text)
	}
}

func TestCrashReason(t *testing.T) {
	if got := crashReason("log\npanic: boom\n\ngoroutine 1\n"); got != ": panic: boom" {
		t.Errorf("crashReason = %q", got)
	}
}

func TestErrors(t *testing.T) {
	c, _ := newTestClient(t)
	_, err := c.Eval(t.Context(), balrepl.Source{Text: "nope"})
	if err == nil || err.Error() != "1:1: Unknown symbol: nope" {
		t.Errorf("error = %v", err)
	}
}

func TestReset(t *testing.T) {
	c, _ := newTestClient(t)
	eval(t, c, "int x = 2;")
	c.Reset()
	if _, err := c.Eval(t.Context(), balrepl.Source{Text: "x"}); err == nil {
		t.Error("x survived the reset")
	}
}

func TestNotices(t *testing.T) {
	c, _ := newTestClient(t)
	if r := eval(t, c, "class C { } C c = new;"); len(r.Notices) != 1 {
		t.Errorf("Notices = %q", r.Notices)
	}
}

func TestEvalFile(t *testing.T) {
	c, _ := newTestClient(t)
	_, err := c.Eval(t.Context(), balrepl.Source{Text: "int x = nope;", File: "app.bal"})
	if err == nil || err.Error() != "app.bal:1:9: Unknown symbol: nope" {
		t.Errorf("error = %v", err)
	}
}
