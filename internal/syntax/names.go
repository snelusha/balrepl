package syntax

import (
	"maps"
	"slices"

	"github.com/ballerina-nutcracker/ballerina/st"
)

func FreeNames(src string) (map[string]bool, bool) {
	root, ok := newSourceParser().parse(src)
	if !ok {
		return nil, false
	}
	names := make(map[string]bool)
	collectNames(root.InternalNode(), make(map[string]bool), names)
	return names, true
}

func collectNames(n st.STNode, bound, free map[string]bool) {
	if !st.IsSTNodePresent(n) {
		return
	}
	skip := st.STNode(nil)
	children := n.ChildBuckets()
	switch n := n.(type) {
	case *st.STSimpleNameReferenceNode:
		if name := tokenName(n.Name); !bound[name] {
			free[name] = true
		}
		return
	case *st.STCaptureBindingPatternNode:
		bound[tokenName(n.VariableName)] = true
		return
	case *st.STRequiredParameterNode:
		defer bind(bound, n.ParamName)
	case *st.STDefaultableParameterNode:
		defer bind(bound, n.ParamName)
	case *st.STIncludedRecordParameterNode:
		defer bind(bound, n.ParamName)
	case *st.STRestParameterNode:
		defer bind(bound, n.ParamName)
	case *st.STSpecificFieldNode:
		if !st.IsSTNodePresent(n.ValueExpr) {
			if name := tokenName(n.FieldName); !bound[name] {
				free[name] = true
			}
		}
	case *st.STFieldAccessExpressionNode:
		skip = n.FieldName
	case *st.STOptionalFieldAccessExpressionNode:
		skip = n.FieldName
	case *st.STMethodCallExpressionNode:
		skip = n.MethodName
	case *st.STRemoteMethodCallActionNode:
		skip = n.MethodName
	case *st.STNamedArgumentNode:
		skip = n.ArgumentName
	case *st.STVariableDeclarationNode:
		// The initializer cannot use the variable.
		children = slices.Clone(children)
		slices.Reverse(children)
	case *st.STImplicitAnonymousFunctionExpressionNode:
		params := make(map[string]bool)
		collectNames(n.Params, map[string]bool{}, params)
		bound = maps.Clone(bound)
		maps.Copy(bound, params)
		skip = n.Params
	case *st.STBlockStatementNode, *st.STFunctionBodyBlockNode, *st.STFunctionDefinition,
		*st.STExplicitAnonymousFunctionExpressionNode, *st.STForEachStatementNode, *st.STQueryExpressionNode,
		*st.STQueryActionNode, *st.STMatchClauseNode, *st.STOnFailClauseNode, *st.STLetExpressionNode,
		*st.STMethodDeclarationNode, *st.STFunctionTypeDescriptorNode:
		bound = maps.Clone(bound)
	}
	for _, child := range children {
		if skip == nil || child != skip {
			collectNames(child, bound, free)
		}
	}
}

func bind(bound map[string]bool, name st.STNode) {
	if st.IsSTNodePresent(name) {
		bound[tokenName(name)] = true
	}
}

func tokenName(n st.STNode) string {
	if token, ok := n.(st.STToken); ok {
		return Unquote(token.Text())
	}
	return ""
}
