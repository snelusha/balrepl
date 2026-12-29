package syntax

import (
	"errors"
	"slices"
	"strings"

	"github.com/ballerina-nutcracker/ballerina/st"
)

var ErrSyntax = errors.New("syntax error")

type Error struct {
	Offset  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func SplitFile(src string) (items []Item, skippedMain bool, err error) {
	root, ok := newSourceParser().parse(src)
	if !ok {
		return nil, false, ErrSyntax
	}
	declared := make(map[string]bool)
	declare := func(key, name string, offset int) error {
		if declared[key] {
			return &Error{offset, name + " is already declared"}
		}
		declared[key] = true
		return nil
	}
	add := func(n st.Node, item Item, err error) error {
		if err == nil {
			err = checkName(item.Name)
		}
		span := n.TextRange()
		tokens, _ := scan(src[span.StartOffset:span.EndOffset])
		first := 0
		if err == nil && item.Kind == Variable && tokens[0].text == "public" {
			first = 1
		}
		item.Offset = span.StartOffset + tokens[first].start
		item.Text = src[item.Offset:span.EndOffset]
		name := Unquote(item.Name)
		key := name
		if item.Kind == Import {
			key = "import " + name
		}
		if err != nil {
			return &Error{item.Offset, err.Error()}
		}
		items = append(items, item)
		return declare(key, name, item.Offset)
	}

	imports := root.Imports()
	for i := range imports.Size() {
		n := imports.Get(i)
		if err := add(n, Item{Kind: Import, Name: importPrefix(n)}, nil); err != nil {
			return nil, false, err
		}
	}
	members := root.Members()
	enums := make(map[string]string)
	for i := range members.Size() {
		n := members.Get(i)
		if f, ok := n.(*st.FunctionDefinition); ok && Unquote(f.FunctionName().Text()) == "main" {
			skippedMain = true
			continue
		}
		item, err := describeMember(n)
		if err := add(n, item, err); err != nil {
			return nil, false, err
		}
		if enum, ok := n.(*st.EnumDeclarationNode); ok {
			for _, m := range enumMembers(enum) {
				name := Unquote(m.Text())
				if err := declare(name, name, m.TextRange().StartOffset); err != nil {
					return nil, false, err
				}
				enums[name] = Unquote(item.Name)
			}
		}
	}
	return order(items, enums), skippedMain, nil
}

func enumMembers(n *st.EnumDeclarationNode) []*st.IdentifierToken {
	var names []*st.IdentifierToken
	list := n.EnumMemberList()
	for member := range list.Iterator() {
		if m, ok := member.(*st.EnumMemberNode); ok {
			names = append(names, m.Identifier())
		}
	}
	return names
}

func EnumMembers(decl string) []string {
	if !strings.Contains(decl, "enum") {
		return nil
	}
	root, ok := newSourceParser().parse(decl)
	if !ok {
		return nil
	}
	var names []string
	members := root.Members()
	for member := range members.Iterator() {
		if enum, ok := member.(*st.EnumDeclarationNode); ok {
			for _, m := range enumMembers(enum) {
				names = append(names, Unquote(m.Text()))
			}
		}
	}
	return names
}

func describeMember(n st.ModuleMemberDeclarationNode) (Item, error) {
	switch n := n.(type) {
	case *st.ModuleVariableDeclarationNode:
		final := false
		qualifiers := n.Qualifiers()
		for q := range qualifiers.Iterator() {
			switch q.Text() {
			case "configurable":
				return Item{}, errors.New("configurable variables are not supported")
			case "final":
				final = true
			}
		}
		return describeBinding(n.TypedBindingPattern(), n.Initializer(), final)
	case *st.FunctionDefinition:
		if Unquote(n.FunctionName().Text()) == "init" {
			return Item{}, errors.New("function init is not supported in a loaded file")
		}
		return describeDeclaration(n)
	case *st.ServiceDeclarationNode:
		return Item{}, errors.New("services are not supported")
	case *st.ListenerDeclarationNode:
		return Item{}, errors.New("listeners are not supported")
	default:
		return describeDeclaration(n)
	}
}

// order puts items after the ones they use, with Tarjan's algorithm. Variables
// stay adjacent where possible, as objects do not outlive a group of them.
func order(items []Item, enums map[string]string) []Item {
	index := make(map[string]int)
	for i, item := range items {
		if item.Kind != Import {
			index[Unquote(item.Name)] = i
		}
	}
	for member, enum := range enums {
		index[member] = index[enum]
	}

	used := make([][]int, len(items))
	needsVariable := make([]bool, len(items))
	for i, item := range items {
		used[i] = uses(item, index)
		needsVariable[i] = item.Kind == Variable
	}
	for changed := true; changed; {
		changed = false
		for i := range items {
			if !needsVariable[i] && slices.ContainsFunc(used[i], func(j int) bool { return needsVariable[j] }) {
				needsVariable[i], changed = true, true
			}
		}
	}

	var ordered []Item
	var stack []int
	visited := make([]int, len(items))
	low := make([]int, len(items))
	placed := make([]bool, len(items))
	count := 0
	var visit func(int)
	visit = func(i int) {
		count++
		visited[i], low[i] = count, count
		stack = append(stack, i)
		for _, j := range used[i] {
			if visited[j] == 0 {
				visit(j)
				low[i] = min(low[i], low[j])
			} else if !placed[j] {
				low[i] = min(low[i], visited[j])
			}
		}
		if low[i] != visited[i] {
			return
		}
		start := slices.Index(stack, i)
		group := slices.Sorted(slices.Values(stack[start:]))
		stack = stack[:start]
		for _, j := range group {
			placed[j] = true
			ordered = append(ordered, items[j])
		}
	}
	visitAll := func(want func(int) bool) {
		for i := range items {
			if visited[i] == 0 && want(i) {
				visit(i)
			}
		}
	}
	visitAll(func(i int) bool { return !needsVariable[i] })
	visitAll(func(i int) bool { return items[i].Kind == Variable })
	visitAll(func(int) bool { return true })
	return ordered
}

func uses(item Item, index map[string]int) []int {
	if item.Kind == Import {
		return nil
	}
	names, _ := FreeNames(item.Text)
	var used []int
	for name := range names {
		if i, ok := index[name]; ok {
			used = append(used, i)
		}
	}
	slices.Sort(used)
	return used
}
