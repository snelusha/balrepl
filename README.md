# balrepl

An interactive prompt for [Ballerina Nutcracker](https://github.com/ballerina-nutcracker/ballerina), and a Go package for evaluating Ballerina code in your own programs.

Requires Go 1.27.

## Command

```sh
go install github.com/snelusha/balrepl/cmd/balrepl@latest
```

```text
>>> int x = 20;
>>> function twice(int n) returns int {
...     return n * 2;
... }
>>> twice(x) + 2
42
```

The final semicolon is optional, and entering a name again replaces it. Two empty lines submit unfinished input as it is. Ctrl-C clears the input or stops running code, and Ctrl-D quits. Type `:help` for commands.

`:load app.bal` evaluates a file in the current session and keeps its variables and declarations. Loading it again replaces what it declared before. `main` is skipped, and files with `init`, services or listeners are not supported.

Piped input is evaluated without prompts, and the exit code is 1 if any of it fails:

```sh
echo '1 + 2' | balrepl
```

## Package

```go
s, err := balrepl.New()
if err != nil {
	return err
}
result, err := s.Eval(ctx, balrepl.Source{Text: "int x = 20; x + 1"})
if err != nil {
	return err
}
fmt.Println(result) // 21
```

Variables and declarations carry over to the next `Eval`.

`Eval` returns a `*CompileError`, a `*RuntimeError` or `ErrInterrupted` when evaluation fails, and leaves the session unchanged. Use `Incomplete` to decide when to ask for another line, `WithPlatform` to control I/O, files and network, and `Snapshot` and `Restore` to save a session.

Evaluated code has the full access of your process. This is not a sandbox. Code interrupted by its context may also keep running in the background.

## Limits

Each input runs as a program of its own, and variables are copied from one to the next.

- An input that fails or is interrupted does not change any variables, even if it was partly done.
- Objects, clients, functions, streams and errors last only for the input that creates them.
- Variables that share a list or map become separate copies in the next input.
- Some readonly, recursive and XML types are not fully kept. Declare variables with a type instead of `var` or `anydata`.
- The command runs each line once it is complete, so put `else` on the line of the closing brace, and start a mutually recursive function on the line where the first one ends.
- Services, listeners and functions named `main` or `init` are not supported.

## License

[MIT](LICENSE)
