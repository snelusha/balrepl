package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/ergochat/readline"
	"golang.org/x/term"

	"github.com/snelusha/balrepl/internal/cli"
	"github.com/snelusha/balrepl/internal/worker"
)

const workerArg = "__worker"

func main() {
	if len(os.Args) == 2 && os.Args[1] == workerArg {
		if err := worker.Serve(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "balrepl worker:", err)
			os.Exit(1)
		}
		return
	}
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "balrepl:", err)
		code = 1
	}
	os.Exit(code)
}

func run() (int, error) {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if flag.NArg() > 0 {
		return 0, fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *showVersion {
		fmt.Println(version())
		return 0, nil
	}

	executable, err := os.Executable()
	if err != nil {
		return 0, err
	}
	client := worker.NewClient(func() *exec.Cmd { return exec.Command(executable, workerArg) }, os.Stdout, os.Stderr)
	defer client.Close()

	cfg := cli.Config{Version: version(), Out: os.Stdout, Err: os.Stderr}
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		editor, err := readline.NewFromConfig(&readline.Config{HistoryFile: historyFile()})
		if err != nil {
			return 0, err
		}
		defer editor.Close()
		cfg.In = editorReader{editor}
		cfg.Interactive = true
		cfg.Color = os.Getenv("NO_COLOR") == ""
	} else {
		cfg.In = plainReader{bufio.NewReader(os.Stdin)}
	}
	return cli.Run(context.Background(), client, cfg), nil
}

type editorReader struct{ *readline.Instance }

func (r editorReader) ReadLine(prompt string) (string, error) {
	r.SetPrompt(prompt)
	line, err := r.Instance.ReadLine()
	if errors.Is(err, readline.ErrInterrupt) {
		return "", cli.ErrClear
	}
	return line, err
}

type plainReader struct{ *bufio.Reader }

func (r plainReader) ReadLine(string) (string, error) {
	line, err := r.ReadString('\n')
	if errors.Is(err, io.EOF) && line != "" {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
}

func historyFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	dir = filepath.Join(dir, "balrepl")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	return filepath.Join(dir, "history")
}

func version() string {
	const runtimeModule = "github.com/ballerina-nutcracker/ballerina/runtime"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "balrepl (unknown version)"
	}
	own := cmp.Or(info.Main.Version, "(devel)")
	for _, dep := range info.Deps {
		if dep.Path == runtimeModule {
			return fmt.Sprintf("balrepl %s (Ballerina Nutcracker %s)", own, dep.Version)
		}
	}
	return "balrepl " + own
}
