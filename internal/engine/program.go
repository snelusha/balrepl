package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/snelusha/balrepl/internal/syntax"
)

type NamedSource struct {
	Name, Text string
	File       string
}

type Var struct {
	Name, Type, Setup, Literal string
	Final                      bool
	File                       string
}

type State struct {
	Imports []NamedSource
	Decls   []NamedSource
	Vars    []Var
}

func (st State) Clone() State {
	return State{slices.Clone(st.Imports), slices.Clone(st.Decls), slices.Clone(st.Vars)}
}

func (st *State) SetImport(imp NamedSource) {
	st.Imports = upsert(st.Imports, imp, func(o NamedSource) bool { return SameName(o.Name, imp.Name) })
}

func (st *State) SetDecl(d NamedSource) {
	st.DropVar(d.Name)
	st.Decls = upsert(st.Decls, d, func(o NamedSource) bool { return SameName(o.Name, d.Name) })
}

func (st *State) SetVar(v Var) {
	st.Decls = slices.DeleteFunc(st.Decls, func(o NamedSource) bool { return SameName(o.Name, v.Name) })
	st.Vars = upsert(st.Vars, v, func(o Var) bool { return SameName(o.Name, v.Name) })
}

func (st *State) DropVar(name string) {
	st.Vars = slices.DeleteFunc(st.Vars, func(o Var) bool { return SameName(o.Name, name) })
}

// Release removes what a file replaces, and returns what else used it. Those
// are removed too, as they could conflict with a half-loaded file.
func (st *State) Release(file string, names []string) (users State) {
	gone := make(map[string]bool)
	for _, name := range names {
		gone[syntax.Unquote(name)] = true
	}
	replaced := func(name, from string) bool {
		return gone[syntax.Unquote(name)] || from == file
	}
	remove := func(name, text string) {
		gone[syntax.Unquote(name)] = true
		for _, member := range syntax.EnumMembers(text) {
			gone[member] = true
		}
	}
	var decls []NamedSource
	for _, d := range st.Decls {
		if replaced(d.Name, d.File) {
			remove(d.Name, d.Text)
		} else {
			decls = append(decls, d)
		}
	}
	var vars []Var
	for _, v := range st.Vars {
		if replaced(v.Name, v.File) {
			remove(v.Name, "")
		} else {
			vars = append(vars, v)
		}
	}

	affected := func(text string) bool {
		used, _ := syntax.FreeNames(text)
		for name := range used {
			if gone[name] {
				return true
			}
		}
		return false
	}
	for found := true; found; {
		found = false
		decls = slices.DeleteFunc(decls, func(d NamedSource) bool {
			if !affected(d.Text) {
				return false
			}
			remove(d.Name, d.Text)
			users.Decls = append(users.Decls, d)
			found = true
			return true
		})
		vars = slices.DeleteFunc(vars, func(v Var) bool {
			if !affected(v.source()) {
				return false
			}
			remove(v.Name, "")
			users.Vars = append(users.Vars, v)
			found = true
			return true
		})
	}
	st.Decls, st.Vars = decls, vars
	return users
}

func (st *State) Add(users State) {
	st.Decls = append(st.Decls, users.Decls...)
	st.Vars = append(st.Vars, users.Vars...)
}

func SameName(a, b string) bool { return syntax.Unquote(a) == syntax.Unquote(b) }

func upsert[T any](list []T, v T, same func(T) bool) []T {
	if i := slices.IndexFunc(list, same); i >= 0 {
		list[i] = v
		return list
	}
	return append(list, v)
}

func Shared(st State, items []syntax.Item) map[string]bool {
	var decls strings.Builder
	for _, d := range st.Decls {
		decls.WriteString(d.Text + "\n")
	}
	for _, item := range items {
		if item.Kind == syntax.Declaration {
			decls.WriteString(item.Text + "\n")
		}
	}
	names, _ := syntax.FreeNames(decls.String())
	return names
}

type Program struct {
	Source
	Names []string
}

type renderer struct {
	text     strings.Builder
	segments []Segment
}

func (r *renderer) owned(name, text string) {
	start := r.text.Len()
	r.text.WriteString(text)
	r.segments = append(r.segments, Segment{Start: start, End: r.text.Len(), Owner: name})
	r.text.WriteByte('\n')
}

func (r *renderer) input(before string, item syntax.Item, after string) {
	r.text.WriteString(before)
	start := r.text.Len()
	r.text.WriteString(item.Text)
	r.segments = append(r.segments, Segment{Start: start, End: r.text.Len(), Origin: item.Offset})
	r.text.WriteString(after + "\n")
}

func Render(st State, input string, items []syntax.Item, completes bool) Program {
	declared := make(map[string]syntax.Kind)
	for _, item := range items {
		if item.Name != "" {
			declared[key(item.Kind, item.Name)] = item.Kind
		}
	}

	r := new(renderer)
	for _, d := range st.Decls {
		if _, ok := declared[key(syntax.Declaration, d.Name)]; !ok {
			r.owned(d.Name, exported(d.Text)+d.Text)
		}
	}
	for _, item := range items {
		if item.Kind == syntax.Declaration {
			r.input(exported(item.Text), item, "")
		}
	}

	// Only locals can be narrowed by type tests.
	shared := Shared(st, items)
	var locals []Var
	var names []string
	for _, v := range st.Vars {
		kind, redeclared := declared[key(syntax.Variable, v.Name)]
		if redeclared && kind == syntax.Declaration {
			continue
		}
		if shared[syntax.Unquote(v.Name)] {
			r.owned(v.Name, v.source())
		} else if !redeclared {
			locals = append(locals, v)
		}
		if !redeclared {
			names = append(names, v.Name)
		}
	}

	r.text.WriteString("public function " + entryFunction + "() returns (any|error)[]|error {\n")
	use := func(name string) {
		if !completes {
			r.text.WriteString("_ = [" + name + "];\n") // unused variables do not compile
		}
	}
	for _, v := range locals {
		r.owned(v.Name, v.source())
		use(v.Name)
	}
	result := "()"
	var extra []string
	for i, item := range items {
		switch item.Kind {
		case syntax.Variable:
			r.input("", item, "")
			names = append(names, item.Name)
			use(item.Name)
		case syntax.Statement:
			r.input("", item, "")
		case syntax.Expression:
			name := syntax.ReservedPrefix + "result"
			if i < len(items)-1 {
				name = fmt.Sprintf("%se%d", syntax.ReservedPrefix, i)
				extra = append(extra, name)
			} else {
				result = name
			}
			r.input("any|error "+name+" = ", item, ";")
			use(name)
		}
	}
	if completes {
		returned := append(append([]string{result}, names...), extra...)
		r.text.WriteString("return [" + strings.Join(returned, ", ") + "];\n")
	}
	r.text.WriteString("}\n")

	return Program{Source: withImports(st, input, items, declared, r), Names: names}
}

// Unused imports do not compile.
func withImports(st State, input string, items []syntax.Item, declared map[string]syntax.Kind, body *renderer) Source {
	head := new(renderer)
	if len(st.Imports) > 0 {
		used, ok := syntax.Prefixes(body.text.String())
		for _, imp := range st.Imports {
			_, redeclared := declared[key(syntax.Import, imp.Name)]
			if (!ok || used[imp.Name]) && !redeclared {
				head.owned(imp.Name, imp.Text)
			}
		}
	}
	for _, item := range items {
		if item.Kind == syntax.Import {
			head.input("", item, "")
		}
	}
	segments := head.segments
	for _, s := range body.segments {
		s.Start += head.text.Len()
		s.End += head.text.Len()
		segments = append(segments, s)
	}
	return Source{Text: head.text.String() + body.text.String(), Input: input, Segments: segments}
}

func key(kind syntax.Kind, name string) string {
	if kind == syntax.Import {
		return "import " + name
	}
	return syntax.Unquote(name)
}

// Unused constants do not compile unless they are public.
func exported(decl string) string {
	if strings.HasPrefix(decl, "const") {
		return "public "
	}
	return ""
}

func (v Var) source() string {
	final := ""
	if v.Final {
		final = "final "
	}
	return v.Setup + final + v.Type + " " + v.Name + " = " + v.Literal + ";"
}
