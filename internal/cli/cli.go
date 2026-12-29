package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/snelusha/balrepl"
	"github.com/snelusha/balrepl/internal/worker"
)

const (
	prompt         = ">>> "
	continuePrompt = "... "
	cyan           = "\x1b[36m"
	boldCyan       = "\x1b[1;36m"
	resetColor     = "\x1b[0m"

	interruptedCode = 130
)

var ErrClear = errors.New("input cleared")

type Evaluator interface {
	Eval(ctx context.Context, src balrepl.Source) (worker.Reply, error)
	Reset()
}

type LineReader interface {
	ReadLine(prompt string) (string, error)
}

type Config struct {
	Version     string
	In          LineReader
	Out, Err    io.Writer
	Color       bool
	Interactive bool
}

type loop struct {
	Config
	eval   Evaluator
	failed bool
}

func Run(ctx context.Context, eval Evaluator, cfg Config) int {
	l := &loop{Config: cfg, eval: eval}
	if l.Interactive {
		fmt.Fprintf(l.Out, "%s\nType :help for help.\n", l.Version)
	}
	pending := ""
	blanks := 0
	for {
		line, err := l.In.ReadLine(l.prompt(pending != ""))
		switch {
		case errors.Is(err, ErrClear):
			pending = ""
			continue
		case errors.Is(err, io.EOF):
			if !l.Interactive && pending != "" && errors.Is(l.submit(ctx, balrepl.Source{Text: pending}), balrepl.ErrInterrupted) {
				return interruptedCode
			}
			return l.exitCode()
		case err != nil:
			fmt.Fprintln(l.Err, "error:", err)
			return 1
		}

		if command := strings.TrimSpace(line); pending == "" && strings.HasPrefix(command, ":") {
			quit, err := l.command(ctx, command)
			if errors.Is(err, balrepl.ErrInterrupted) && !l.Interactive {
				return interruptedCode
			}
			if quit {
				return l.exitCode()
			}
			continue
		}
		if strings.TrimSpace(line) != "" {
			blanks = 0
		} else if blanks++; pending == "" {
			continue
		}
		pending += line + "\n"
		if (blanks < 2 || !l.Interactive) && balrepl.Incomplete(pending) {
			continue
		}
		err = l.submit(ctx, balrepl.Source{Text: pending})
		pending = ""
		if errors.Is(err, balrepl.ErrInterrupted) && !l.Interactive {
			return interruptedCode
		}
	}
}

func (l *loop) exitCode() int {
	if l.failed && !l.Interactive {
		return 1
	}
	return 0
}

func (l *loop) prompt(continued bool) string {
	if !l.Interactive {
		return ""
	}
	p, color := prompt, boldCyan
	if continued {
		p, color = continuePrompt, cyan
	}
	if l.Color {
		return color + p + resetColor
	}
	return p
}

func (l *loop) submit(ctx context.Context, src balrepl.Source) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	reply, err := l.eval.Eval(ctx, src)
	if errors.Is(err, balrepl.ErrInterrupted) {
		fmt.Fprintln(l.Err, "interrupted")
		return err
	}
	if err != nil {
		l.failed = true
		for line := range strings.Lines(err.Error()) {
			fmt.Fprintln(l.Err, "error:", strings.TrimSuffix(line, "\n"))
		}
		return err
	}
	for _, notice := range reply.Notices {
		fmt.Fprintln(l.Err, "note:", notice)
	}
	if reply.HasValue {
		fmt.Fprintln(l.Out, reply.Text)
	}
	return nil
}

const help = `Enter Ballerina expressions, statements, declarations or imports.
Unfinished input continues on the next line; two empty lines submit it as it is.
Ctrl-C clears the input or stops running code. Ctrl-D quits.

  :help         show this help
  :load <file>  evaluate a .bal file, except main()
  :reset        forget all imports, declarations and variables
  :quit         quit
`

func (l *loop) command(ctx context.Context, line string) (quit bool, err error) {
	if name, _, _ := strings.Cut(strings.ReplaceAll(line, "\t", " "), " "); name == ":load" {
		return false, l.load(ctx, strings.TrimSpace(line[len(name):]))
	}
	switch line {
	case ":help":
		fmt.Fprint(l.Out, help)
	case ":reset":
		l.eval.Reset()
	case ":quit":
		return true, nil
	default:
		l.fail("unknown command %s; type :help for help", line)
	}
	return false, nil
}

func (l *loop) load(ctx context.Context, path string) error {
	if path == "" {
		l.fail(":load needs a file, as in :load app.bal")
		return nil
	}
	text, err := os.ReadFile(path)
	if err != nil {
		l.fail("%v", err)
		return nil
	}
	return l.submit(ctx, balrepl.Source{Text: strings.TrimPrefix(string(text), "\ufeff"), File: path})
}

func (l *loop) fail(format string, args ...any) {
	l.failed = true
	fmt.Fprintf(l.Err, "error: "+format+"\n", args...)
}
