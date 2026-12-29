package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing/fstest"

	"github.com/ballerina-nutcracker/ballerina/bir"
	_ "github.com/ballerina-nutcracker/ballerina/lib/rt" // native library functions
	"github.com/ballerina-nutcracker/ballerina/platform/pal"
	"github.com/ballerina-nutcracker/ballerina/projects"
	"github.com/ballerina-nutcracker/ballerina/runtime"
	"github.com/ballerina-nutcracker/ballerina/semtypes"
	"github.com/ballerina-nutcracker/ballerina/tools/diagnostics"
	"github.com/ballerina-nutcracker/ballerina/values"
)

const (
	fileName      = "repl.bal"
	entryFunction = "balrepl_run"
	mainFunction  = "balrepl_main"

	// trap also unwraps panics that cross from a started strand.
	mainSource = "\npublic function " + mainFunction + "() returns (any|error)[]|error {\nreturn trap " + entryFunction + "();\n}\n"
)

var ErrInterrupted = errors.New("evaluation interrupted")

type Diagnostic struct {
	File         string
	Message      string
	Line, Column int
}

func (d Diagnostic) String() string {
	position := ""
	if d.File != "" {
		position = d.File + ":"
	}
	if d.Line != 0 {
		position += fmt.Sprintf("%d:%d:", d.Line, d.Column)
	}
	if position == "" {
		return d.Message
	}
	return position + " " + d.Message
}

type CompileError struct{ Diagnostics []Diagnostic }

func (e *CompileError) Error() string {
	lines := make([]string, len(e.Diagnostics))
	for i, d := range e.Diagnostics {
		lines[i] = d.String()
	}
	return strings.Join(lines, "\n")
}

type RuntimeError struct{ Value *values.Error }

func (e *RuntimeError) Error() string { return e.Value.Message }

type Source struct {
	Text     string
	Input    string
	Segments []Segment
}

type Segment struct {
	Start, End int
	Origin     int
	Owner      string
}

type Output struct {
	Values  []values.BalValue
	Locals  map[string]semtypes.SemType
	TypeCtx semtypes.Context
}

type Engine struct {
	platform pal.Platform
	home     fs.FS
}

func New(platform pal.Platform, home fs.FS) *Engine {
	return &Engine{platform, home}
}

type compiled struct {
	packages []*bir.BIRPackage
	types    semtypes.Env
}

func (e *Engine) Check(src Source) error {
	return guard(func() error {
		_, err := e.compile(src)
		ce, ok := errors.AsType[*CompileError](err)
		if !ok {
			return err
		}
		var kept []Diagnostic
		for _, d := range ce.Diagnostics {
			if !strings.HasPrefix(d.Message, "unused import prefix") {
				kept = append(kept, d)
			}
		}
		if len(kept) == 0 {
			return nil
		}
		return &CompileError{kept}
	})
}

func (e *Engine) Run(ctx context.Context, src Source) (*Output, error) {
	type result struct {
		out *Output
		err error
	}
	g := new(gate)
	done := make(chan result, 1)
	go func() {
		var r result
		r.err = guard(func() error {
			src.Text += mainSource
			program, err := e.compile(src)
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ErrInterrupted
			}
			r.out, err = e.run(program, g)
			return err
		})
		done <- r
	}()
	select {
	case r := <-done:
		return r.out, r.err
	case <-ctx.Done():
		g.close()
		return nil, ErrInterrupted
	}
}

func guard(f func() error) (err error) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case *values.Error:
			err = &RuntimeError{r}
		default:
			err = fmt.Errorf("internal error: %v", r)
		}
	}()
	return f()
}

func (e *Engine) compile(src Source) (*compiled, error) {
	files := fstest.MapFS{fileName: {Data: []byte(src.Text)}}
	loaded, err := projects.Load(files, fileName, projects.ProjectLoadConfig{BallerinaEnvFs: e.home})
	if err != nil {
		return nil, err
	}
	if result := loaded.Diagnostics(); result.HasErrors() {
		return nil, compileError(src, result, nil)
	}
	project := loaded.Project()
	compilation := project.CurrentPackage().Compilation()
	if result := compilation.DiagnosticResult(); result.HasErrors() {
		return nil, compileError(src, result, compilation.DiagnosticEnv())
	}
	backend := projects.NewBallerinaBackend(compilation)
	if result := backend.DiagnosticResult(); result.HasErrors() {
		return nil, compileError(src, result, compilation.DiagnosticEnv())
	}
	packages := backend.BIRPackages()
	if len(packages) == 0 {
		return nil, errors.New("compiler produced no program")
	}
	return &compiled{packages, project.Environment().TypeEnv()}, nil
}

func (e *Engine) run(program *compiled, g *gate) (*Output, error) {
	platform, release := runPlatform(e.platform, g)
	defer release()
	rt := runtime.NewRuntime(platform, program.types)
	defer rt.Listen()
	for _, pkg := range program.packages {
		if err := rt.Init(*pkg); err != nil {
			message, _, _ := strings.Cut(err.Error(), "\n        at ")
			return nil, errors.New(message)
		}
	}

	main := program.packages[len(program.packages)-1]
	org, name := main.PackageID.OrgName.Value(), main.PackageID.PkgName.Value()
	fn, ok := runtime.LookupFunction(rt, org, name, mainFunction)
	if !ok {
		return nil, errors.New("internal error: entry function not found")
	}
	returned, err := runtime.InvokeFunction(rt, fn, nil)
	if err != nil {
		return nil, err
	}
	switch v := returned.(type) {
	case *values.Error:
		return nil, &RuntimeError{v}
	case *values.List:
		out := &Output{
			Values:  make([]values.BalValue, v.Len()),
			Locals:  locals(main, org+"/"+name+":"+entryFunction),
			TypeCtx: semtypes.ContextFrom(program.types),
		}
		for i := range out.Values {
			out.Values[i] = v.Get(i)
		}
		return out, nil
	default:
		return nil, errors.New("return is only supported inside a function")
	}
}

func locals(pkg *bir.BIRPackage, key string) map[string]semtypes.SemType {
	types := make(map[string]semtypes.SemType)
	for i := range pkg.Functions {
		if pkg.Functions[i].FunctionLookupKey != key {
			continue
		}
		for _, v := range pkg.Functions[i].LocalVars {
			types[fmt.Sprint(v.GetName())] = v.GetType()
		}
	}
	return types
}

func compileError(src Source, result projects.DiagnosticResult, env *diagnostics.DiagnosticEnv) error {
	var list []Diagnostic
	for _, d := range result.Errors() {
		diag := Diagnostic{Message: d.Message()}
		loc := d.Location()
		if env != nil && !diagnostics.IsLocationEmpty(loc) && diagnostics.LocationHasSource(loc) && env.FileName(loc) == fileName {
			src.locate(&diag, loc.StartOffset())
		}
		list = append(list, diag)
	}
	return &CompileError{list}
}

func (s Source) locate(d *Diagnostic, offset int) {
	for _, seg := range s.Segments {
		if offset < seg.Start || offset > seg.End {
			continue
		}
		if seg.Owner != "" {
			d.Message = fmt.Sprintf("conflicts with %s: %s", seg.Owner, d.Message)
			return
		}
		d.Line, d.Column = Position(s.Input, seg.Origin+offset-seg.Start)
		return
	}
}

func Position(text string, offset int) (line, column int) {
	before := text[:min(offset, len(text))]
	line = strings.Count(before, "\n") + 1
	return line, len([]rune(before[strings.LastIndexByte(before, '\n')+1:])) + 1
}
