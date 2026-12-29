package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/snelusha/balrepl"
	"github.com/snelusha/balrepl/internal/worker"
)

type session struct{ *balrepl.Session }

func (s session) Eval(ctx context.Context, src balrepl.Source) (worker.Reply, error) {
	r, err := s.Session.Eval(ctx, src)
	return worker.Reply{Text: r.String(), HasValue: r.Value != nil, Notices: r.Notices}, err
}

type script struct {
	lines   []any
	prompts []string
}

func (s *script) ReadLine(prompt string) (string, error) {
	s.prompts = append(s.prompts, prompt)
	if len(s.lines) == 0 {
		return "", io.EOF
	}
	next := s.lines[0]
	s.lines = s.lines[1:]
	if err, ok := next.(error); ok {
		return "", err
	}
	return next.(string), nil
}

type transcript struct {
	out, err string
	prompts  []string
	code     int
}

func run(t *testing.T, cfg Config, lines ...any) transcript {
	t.Helper()
	s, err := balrepl.New()
	if err != nil {
		t.Fatal(err)
	}
	in := &script{lines: lines}
	var out, errOut bytes.Buffer
	cfg.In, cfg.Out, cfg.Err = in, &out, &errOut
	code := Run(t.Context(), session{s}, cfg)
	return transcript{out.String(), errOut.String(), in.prompts, code}
}

func TestPrompts(t *testing.T) {
	got := run(t, Config{Interactive: true}, "function f() {", "}")
	if want := []string{">>> ", "... ", ">>> "}; !slices.Equal(got.prompts, want) {
		t.Errorf("prompts = %q, want %q", got.prompts, want)
	}
	got = run(t, Config{Interactive: true, Color: true}, "[1,", "2]")
	if want := []string{"\x1b[1;36m>>> \x1b[0m", "\x1b[36m... \x1b[0m", "\x1b[1;36m>>> \x1b[0m"}; !slices.Equal(got.prompts, want) {
		t.Errorf("prompts = %q, want %q", got.prompts, want)
	}
}

func TestBanner(t *testing.T) {
	got := run(t, Config{Interactive: true, Version: "balrepl v1"})
	if got.out != "balrepl v1\nType :help for help.\n" {
		t.Errorf("interactive: %q", got.out)
	}
	if got := run(t, Config{Version: "balrepl v1"}); got.out != "" {
		t.Errorf("piped: %q", got.out)
	}
}

func TestPrintsValue(t *testing.T) {
	if got := run(t, Config{}, "int x = 1", "x + 2"); got.out != "3\n" || got.err != "" || got.code != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestErrorContinues(t *testing.T) {
	for interactive, code := range map[bool]int{true: 0, false: 1} {
		got := run(t, Config{Interactive: interactive}, "nope", "1")
		if got.err != "error: 1:1: Unknown symbol: nope\n" || !strings.Contains(got.out, "1\n") || got.code != code {
			t.Errorf("interactive %v: got %+v", interactive, got)
		}
	}
}

func TestNotice(t *testing.T) {
	got := run(t, Config{}, "class C { } C c = new;")
	if !strings.HasPrefix(got.err, "note: c was not kept") || got.code != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestBlankLines(t *testing.T) {
	got := run(t, Config{Interactive: true}, "function f() returns int {", "", "return 1;", "}", "f()")
	if got.err != "" || !strings.Contains(got.out, "1\n") {
		t.Errorf("one blank line: %+v", got)
	}
	got = run(t, Config{Interactive: true}, "[1,", "", "")
	if got.err == "" || !slices.Equal(got.prompts, []string{">>> ", "... ", "... ", ">>> "}) {
		t.Errorf("two blank lines: %+v", got)
	}
}

func TestClear(t *testing.T) {
	got := run(t, Config{Interactive: true}, "function f() {", ErrClear, "1")
	if got.err != "" || !slices.Equal(got.prompts, []string{">>> ", "... ", ">>> ", ">>> "}) {
		t.Errorf("got %+v", got)
	}
}

func TestCommands(t *testing.T) {
	got := run(t, Config{}, ":help")
	for _, want := range []string{":help", ":load", ":reset", ":quit"} {
		if !strings.Contains(got.out, want) {
			t.Errorf("help lacks %s: %q", want, got.out)
		}
	}
	if got := run(t, Config{Interactive: true}, "int x = 1", ":reset", "x"); !strings.Contains(got.err, "Unknown symbol") {
		t.Errorf("reset: %+v", got)
	}
	if got := run(t, Config{Interactive: true}, ":quit", "1"); got.code != 0 || len(got.prompts) != 1 {
		t.Errorf("quit: %+v", got)
	}
	if got := run(t, Config{Interactive: true}, ":nope"); !strings.Contains(got.err, "unknown command :nope") {
		t.Errorf("unknown: %+v", got)
	}
}

func TestPipedNoPrompt(t *testing.T) {
	got := run(t, Config{}, "1")
	if got.out != "1\n" || got.prompts[0] != "" {
		t.Errorf("got %+v", got)
	}
}

func TestEndOfInputSubmits(t *testing.T) {
	if got := run(t, Config{}, "function f() {"); got.err == "" || got.code != 1 {
		t.Errorf("got %+v", got)
	}
}

type interrupted struct{ session }

func (interrupted) Eval(context.Context, balrepl.Source) (worker.Reply, error) {
	return worker.Reply{}, balrepl.ErrInterrupted
}

func TestInterrupted(t *testing.T) {
	for interactive, code := range map[bool]int{true: 0, false: 130} {
		var errOut bytes.Buffer
		got := Run(t.Context(), interrupted{}, Config{
			In: &script{lines: []any{"1"}}, Out: io.Discard, Err: &errOut, Interactive: interactive,
		})
		if got != code || errOut.String() != "interrupted\n" {
			t.Errorf("interactive %v: code %d, err %q", interactive, got, errOut.String())
		}
	}
}

func TestReadFailure(t *testing.T) {
	if got := run(t, Config{}, errors.New("disk")); got.code != 1 || !strings.Contains(got.err, "disk") {
		t.Errorf("got %+v", got)
	}
}

func writeFile(t *testing.T, name, text string) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadCommand(t *testing.T) {
	writeFile(t, "my app.bal", "int x = 20;\npublic function main() { }")
	got := run(t, Config{}, ":load my app.bal", "x")
	if got.out != "20\n" || got.err != "note: main() was skipped\n" || got.code != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestLoadCommandErrors(t *testing.T) {
	writeFile(t, "bad.bal", "int x = nope;")
	for line, want := range map[string]string{
		":load":             "error: :load needs a file, as in :load app.bal\n",
		":load missing.bal": "missing.bal",
		":load bad.bal":     "error: bad.bal:1:9: Unknown symbol: nope\n",
		":loadx":            "unknown command :loadx",
	} {
		got := run(t, Config{}, line, "1")
		if !strings.Contains(got.err, want) || got.out != "1\n" || got.code != 1 {
			t.Errorf("%s: got %+v, want error %q", line, got, want)
		}
	}
}

func TestLoadCommandEncoding(t *testing.T) {
	writeFile(t, "app.bal", "\ufeffint x = 1;\r\nint y = 2;\r\n")
	if got := run(t, Config{}, ":load app.bal", "x + y"); got.out != "3\n" || got.err != "" {
		t.Errorf("got %+v", got)
	}
}

func TestLoadCommandInterrupted(t *testing.T) {
	writeFile(t, "app.bal", "int x = 1;")
	var errOut bytes.Buffer
	code := Run(t.Context(), interrupted{}, Config{
		In: &script{lines: []any{":load app.bal"}}, Out: io.Discard, Err: &errOut,
	})
	if code != interruptedCode || errOut.String() != "interrupted\n" {
		t.Errorf("code %d, err %q", code, errOut.String())
	}
}
