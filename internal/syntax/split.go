package syntax

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ballerina-nutcracker/ballerina/context"
	"github.com/ballerina-nutcracker/ballerina/parser"
	"github.com/ballerina-nutcracker/ballerina/semtypes"
	"github.com/ballerina-nutcracker/ballerina/st"
)

const ReservedPrefix = "balrepl_"

var (
	errDestructuring = errors.New("destructuring declarations are not supported")
	errUnsupported   = errors.New("this kind of declaration is not supported")
)

type Kind int

const (
	Import Kind = iota
	Declaration
	Variable
	Statement
	Expression
)

type Item struct {
	Kind   Kind
	Name   string
	Type   string
	Final  bool
	Text   string
	Offset int
}

func Split(src string) ([]Item, error) {
	p := newSourceParser()
	var items []Item
	tokens, _ := scan(src)
	for len(tokens) > 0 {
		item, used, err := p.next(src, tokens)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		tokens = tokens[used:]
	}
	return items, nil
}

func (p *sourceParser) next(src string, tokens []token) (Item, int, error) {
	start := tokens[0].start
	for i := range tokens {
		if !endsItem(src, tokens, i) {
			continue
		}
		item, ok, err := p.classify(src[start:tokens[i].end()], tokens[:i+1])
		if err != nil {
			return Item{}, 0, err
		}
		if ok {
			item.Offset = start
			return item, i + 1, nil
		}
		if tokens[i].text == ";" {
			break
		}
	}
	return Item{Kind: Statement, Text: src[start:tokens[len(tokens)-1].end()], Offset: start}, len(tokens), nil
}

func endsItem(src string, tokens []token, i int) bool {
	t := tokens[i]
	if i == len(tokens)-1 {
		return true
	}
	if t.depth > 0 {
		return false
	}
	next := tokens[i+1]
	switch t.text {
	case ";":
		return true
	case "}":
		if next.isIdent() {
			return !slices.Contains([]string{"else", "on", "is"}, next.text)
		}
		return !strings.Contains(";.?=+-*/%&|^<>!:,", next.text) && strings.Contains(src[t.end():next.start], "\n")
	}
	return false
}

// The parser is slow to recover from errors, so forms are not tried in turn.
func (p *sourceParser) classify(text string, tokens []token) (Item, bool, error) {
	form, err := formOf(tokens)
	if err != nil {
		return Item{}, false, err
	}
	bare := strings.TrimSuffix(text, ";")
	if form != expressionForm && (!strings.HasSuffix(text, "}") || needsSemicolon(form, tokens)) {
		text = bare + ";"
	}
	switch form {
	case moduleForm:
		root, ok := p.parse(text)
		if !ok || size(root) != 1 {
			return Item{}, false, nil
		}
		item, err := describe(root)
		if err == nil {
			err = checkName(item.Name)
		}
		item.Text = text
		return item, true, err
	case expressionForm:
		_, ok := p.parse("function f() {\nany|error r = " + bare + ";\n}")
		return Item{Kind: Expression, Text: bare}, ok, nil
	default:
		statement, ok := p.statement(text)
		if !ok {
			return Item{}, false, nil
		}
		variable, ok := statement.(*st.VariableDeclarationNode)
		if !ok {
			return Item{Kind: Statement, Text: text}, true, nil
		}
		item, err := describeVariable(variable)
		if err == nil {
			err = checkName(item.Name)
		}
		item.Text = text
		return item, true, err
	}
}

func (p *sourceParser) statement(text string) (st.Node, bool) {
	root, ok := p.parse("function f() {\n" + text + "\n}")
	if !ok || size(root) != 1 {
		return nil, false
	}
	members := root.Members()
	function, ok := members.Get(0).(*st.FunctionDefinition)
	if !ok {
		return nil, false
	}
	body, ok := function.FunctionBody().(*st.FunctionBodyBlockNode)
	if !ok {
		return nil, false
	}
	statements := body.Statements()
	if statements.Size() == 0 {
		return nil, true
	}
	return statements.Get(0), true
}

func size(root *st.ModulePart) int {
	imports, members := root.Imports(), root.Members()
	return imports.Size() + members.Size()
}

func checkName(name string) error {
	if strings.HasPrefix(Unquote(name), ReservedPrefix) {
		return fmt.Errorf("names starting with %s are reserved", ReservedPrefix)
	}
	return nil
}

func describe(root *st.ModulePart) (Item, error) {
	if imports := root.Imports(); imports.Size() == 1 {
		return Item{Kind: Import, Name: importPrefix(imports.Get(0))}, nil
	}
	members := root.Members()
	return describeDeclaration(members.Get(0))
}

func describeDeclaration(n st.ModuleMemberDeclarationNode) (Item, error) {
	switch n := n.(type) {
	case *st.FunctionDefinition:
		name := n.FunctionName().Text()
		if bare := Unquote(name); bare == "main" || bare == "init" {
			return Item{}, fmt.Errorf("function %s is not supported here; give it another name and call it", bare)
		}
		return Item{Kind: Declaration, Name: name}, nil
	case *st.TypeDefinitionNode:
		return Item{Kind: Declaration, Name: n.TypeName().Text()}, nil
	case *st.ClassDefinitionNode:
		return Item{Kind: Declaration, Name: n.ClassName().Text()}, nil
	case *st.EnumDeclarationNode:
		return Item{Kind: Declaration, Name: n.Identifier().Text()}, nil
	case *st.ConstantDeclarationNode:
		return Item{Kind: Declaration, Name: n.VariableName().Text()}, nil
	default:
		return Item{}, errUnsupported
	}
}

func describeVariable(n *st.VariableDeclarationNode) (Item, error) {
	return describeBinding(n.TypedBindingPattern(), n.Initializer(), n.FinalKeyword() != nil)
}

func describeBinding(binding *st.TypedBindingPatternNode, initializer st.ExpressionNode, final bool) (Item, error) {
	capture, ok := binding.BindingPattern().(*st.CaptureBindingPatternNode)
	if !ok {
		return Item{}, errDestructuring
	}
	name := capture.VariableName().Text()
	if initializer == nil {
		return Item{}, fmt.Errorf("variable %s needs an initial value", name)
	}
	span := binding.TypeDescriptor().TextRange()
	return Item{
		Kind:  Variable,
		Name:  name,
		Type:  binding.SyntaxTree().TextDocument().String()[span.StartOffset:span.EndOffset],
		Final: final,
	}, nil
}

func importPrefix(n *st.ImportDeclarationNode) string {
	if alias := n.Prefix(); alias != nil {
		return alias.Prefix().Text()
	}
	parts := n.ModuleName()
	return parts.Get(parts.Size() - 1).Text()
}

func Prefixes(src string) (map[string]bool, bool) {
	root, ok := newSourceParser().parse(src)
	if !ok {
		return nil, false
	}
	used := make(map[string]bool)
	var visit func(st.STNode)
	visit = func(n st.STNode) {
		if !st.IsSTNodePresent(n) {
			return
		}
		if ref, ok := n.(*st.STQualifiedNameReferenceNode); ok {
			if prefix, ok := ref.ModulePrefix.(st.STToken); ok {
				used[prefix.Text()] = true
			}
		}
		for _, child := range n.ChildBuckets() {
			visit(child)
		}
	}
	visit(root.InternalNode())
	return used, true
}

type sourceParser struct{ env *context.CompilerEnvironment }

func newSourceParser() *sourceParser {
	return &sourceParser{context.NewCompilerEnvironment(semtypes.CreateTypeEnv(), context.TraceOff)}
}

func (p *sourceParser) parse(src string) (*st.ModulePart, bool) {
	cx := context.NewCompilerContext(p.env)
	tree, err := parser.GetSyntaxTree(cx, "input.bal", src)
	if err != nil || cx.HasErrors() || tree.HasDiagnostics() {
		return nil, false
	}
	root, ok := tree.RootNode.(*st.ModulePart)
	return root, ok
}
