package syntax

import "slices"

type form int

const (
	moduleForm form = iota
	variableForm
	statementForm
	expressionForm
)

var (
	qualifiers = []string{
		"public", "private", "isolated", "client", "readonly", "distinct", "service", "transactional", "final", "configurable",
	}
	statementWords = []string{
		"if", "while", "foreach", "lock", "do", "match", "return", "break", "continue", "panic", "fail", "fork", "retry", "transaction", "worker",
	}
	declarationWords = []string{"import", "type", "class", "enum", "const", "@"}
	unsupportedWords = []string{"listener", "annotation", "xmlns"}
	queryWords       = []string{"let", "from"}
)

func leadWord(tokens []token) int {
	i := 0
	for i < len(tokens)-1 && slices.Contains(qualifiers, tokens[i].text) && tokens[i+1].isIdent() {
		i++
	}
	return i
}

func formOf(tokens []token) (form, error) {
	i := leadWord(tokens)
	word := tokens[i].text
	named := i+1 < len(tokens) && tokens[i+1].isIdent()
	switch {
	case tokens[0].text == "service" && word != "class", slices.Contains(unsupportedWords, word) && named:
		return 0, errUnsupported
	case slices.Contains(declarationWords, word), word == "function" && named:
		return moduleForm, nil
	case slices.Contains(statementWords, word):
		return statementForm, nil
	case slices.Contains(queryWords, word):
		return expressionForm, nil
	}
	assign := slices.IndexFunc(tokens, func(t token) bool { return t.text == "=" && t.depth == 0 && isAssign(tokens, t) })
	if assign < 0 {
		if len(tokens) > 1 && isBareDeclaration(tokens) {
			return variableForm, nil
		}
		return expressionForm, nil
	}
	// "T x =" declares, while "x =", "a.x =" and "x +=" assign.
	if assign > 1 && tokens[assign-1].isIdent() && tokens[assign-2].text != "." {
		return variableForm, nil
	}
	return statementForm, nil
}

func needsSemicolon(form form, tokens []token) bool {
	word := tokens[leadWord(tokens)].text
	switch form {
	case expressionForm:
		return false
	case variableForm:
		return true
	case statementForm:
		return !slices.Contains(statementWords, word) || slices.Contains([]string{"return", "panic", "fail"}, word)
	}
	if word != "function" {
		return slices.Contains([]string{"import", "type", "const"}, word)
	}
	for i, t := range tokens[1:] {
		if t.text == ">" && t.depth == 0 && tokens[i].text == "=" {
			return true
		}
	}
	return false
}

func isBareDeclaration(tokens []token) bool {
	tokens = slices.DeleteFunc(slices.Clone(tokens), func(t token) bool { return t.text == ";" })
	return len(tokens) == 2 && tokens[0].isIdent() && tokens[1].isIdent() &&
		!slices.Contains([]string{"check", "checkpanic", "trap", "start", "wait", "typeof", "new"}, tokens[0].text)
}

func isAssign(tokens []token, t token) bool {
	i := slices.Index(tokens, t)
	adjacent := func(j, k int) string {
		if j < 0 || k >= len(tokens) || tokens[j].end() != tokens[k].start {
			return ""
		}
		if j == i {
			return tokens[k].text
		}
		return tokens[j].text
	}
	if next := adjacent(i, i+1); next == "=" || next == ">" {
		return false
	}
	switch prev := adjacent(i-1, i); prev {
	case "=", "!":
		return false
	case "<", ">":
		return i > 1 && tokens[i-2].text == prev && tokens[i-2].end() == tokens[i-1].start
	}
	return true
}
