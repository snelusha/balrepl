// Package balrepl evaluates Ballerina code interactively.
//
// Each input runs as a program of its own, and the values of variables are
// copied to the next one. Evaluated code has the full access of the process.
package balrepl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/ballerina-nutcracker/ballerina/semtypes"

	"github.com/snelusha/balrepl/internal/engine"
	"github.com/snelusha/balrepl/internal/syntax"
)

// Source is code to evaluate.
type Source struct {
	Text string
}

// Session evaluates inputs in order. It is safe for concurrent use.
type Session struct {
	mu     sync.Mutex
	engine *engine.Engine
	state  engine.State
}

// New returns an empty session.
func New(opts ...Option) (*Session, error) {
	c, err := newConfig(opts)
	if err != nil {
		return nil, err
	}
	return &Session{engine: engine.New(*c.platform, c.home)}, nil
}

// Incomplete reports whether text needs more lines.
func Incomplete(text string) bool { return syntax.Incomplete(text) }

// Eval evaluates src. If it fails, the session does not change.
//
// If ctx ends first, Eval returns [ErrInterrupted] at once, but the code keeps
// running until it finishes or next writes output.
func (s *Session) Eval(ctx context.Context, src Source) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items, err := syntax.Split(src.Text)
	if err != nil {
		return Result{}, &CompileError{Diagnostics: []Diagnostic{{Message: err.Error()}}}
	}
	e := evaluation{engine: s.engine, input: src.Text, state: s.state.Clone()}
	for _, group := range groups(e.state, items) {
		if err := e.eval(ctx, group); err != nil {
			return Result{}, err
		}
	}
	s.state = e.state
	return e.result, nil
}

// Reset forgets all imports, declarations and variables.
func (s *Session) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = engine.State{}
}

// Snapshot returns the state of the session for [Session.Restore].
func (s *Session) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Marshal(s.state)
}

// Restore replaces the state of the session with a snapshot.
func (s *Session) Restore(snapshot []byte) error {
	var state engine.State
	if err := json.Unmarshal(snapshot, &state); err != nil {
		return fmt.Errorf("restore session: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
	return nil
}

// Imports get their own group: an unused one hides other errors.
func groups(st engine.State, items []syntax.Item) [][]syntax.Item {
	shared := engine.Shared(st, items)
	var result [][]syntax.Item
	declared := make(map[string]bool)
	var last syntax.Item
	split := true
	for _, item := range items {
		name := syntax.Unquote(item.Name)
		if split || phase(item) != phase(last) || declared[name] {
			result = append(result, nil)
			clear(declared)
		}
		result[len(result)-1] = append(result[len(result)-1], item)
		if name != "" {
			declared[name] = true
		}
		split = item.Kind == syntax.Variable && shared[name]
		last = item
	}
	return result
}

func phase(item syntax.Item) syntax.Kind { return min(item.Kind, syntax.Variable) }

type evaluation struct {
	engine *engine.Engine
	input  string
	state  engine.State
	result Result
}

func (e *evaluation) eval(ctx context.Context, items []syntax.Item) error {
	if ctx.Err() != nil {
		return ErrInterrupted
	}
	e.result.Value = nil
	if phase(items[0]) != syntax.Variable {
		if err := e.engine.Check(engine.Render(e.state, e.input, items, true).Source); err != nil {
			return err
		}
		for _, item := range items {
			source := engine.NamedSource{Name: item.Name, Text: item.Text}
			if item.Kind == syntax.Import {
				e.state.SetImport(source)
			} else {
				e.state.SetDecl(source)
			}
		}
		return nil
	}

	program := engine.Render(e.state, e.input, items, true)
	out, err := e.engine.Run(ctx, program.Source)
	if endUnreachable(err) {
		out, err = e.engine.Run(ctx, engine.Render(e.state, e.input, items, false).Source)
	}
	if err != nil {
		return err
	}
	if items[len(items)-1].Kind == syntax.Expression {
		e.result.Value = out.Values[0]
	}
	return e.keep(program.Names, items, out)
}

func (e *evaluation) keep(names []string, items []syntax.Item, out *engine.Output) error {
	before := slices.Clone(e.state.Vars)
	for i, name := range names {
		v := engine.Var{Name: name}
		if j := slices.IndexFunc(items, func(it syntax.Item) bool {
			return it.Kind == syntax.Variable && engine.SameName(it.Name, name)
		}); j >= 0 {
			v.Type, v.Final = items[j].Type, items[j].Final
		} else if j := slices.IndexFunc(e.state.Vars, func(v engine.Var) bool { return engine.SameName(v.Name, name) }); j >= 0 {
			v = e.state.Vars[j]
		}

		declared, ok := out.Locals[syntax.Unquote(name)]
		if !ok {
			declared = semtypes.Never
		}
		if err := v.SetValue(out.TypeCtx, declared, out.Values[i+1]); err != nil {
			e.notice("%s was not kept: its value (%v) cannot be carried to the next input", name, err)
			e.state.DropVar(name)
			continue
		}
		if v.Type == "var" {
			source, ok := engine.TypeSource(out.TypeCtx, declared)
			if !ok {
				source = "anydata"
				e.notice("%s is kept as anydata; declare it with a type instead of var to keep its type", name)
			}
			v.Type = source
		}
		e.state.SetVar(v)
	}
	if slices.Equal(before, e.state.Vars) {
		return nil
	}
	// A new type or a lost variable can break declarations that use it.
	return e.engine.Check(engine.Render(e.state, "", nil, true).Source)
}

func (e *evaluation) notice(format string, args ...any) {
	e.result.Notices = append(e.result.Notices, fmt.Sprintf(format, args...))
}

func endUnreachable(err error) bool {
	ce, ok := errors.AsType[*CompileError](err)
	return ok && !slices.ContainsFunc(ce.Diagnostics, func(d Diagnostic) bool {
		return d.Line != 0 || !strings.EqualFold(d.Message, "unreachable code")
	})
}
