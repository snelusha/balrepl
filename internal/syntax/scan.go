package syntax

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type token struct {
	text  string
	start int
	depth int
}

func (t token) end() int { return t.start + len(t.text) }

func (t token) isIdent() bool {
	r, _ := utf8.DecodeRuneInString(t.text)
	return isIdentStart(r)
}

func isIdentStart(r rune) bool { return r == '_' || r == '\'' || unicode.IsLetter(r) }

func isIdentPart(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func scan(src string) (tokens []token, open bool) {
	const interpolation = '$'
	var stack []byte
	emit := func(start, end int) {
		tokens = append(tokens, token{src[start:end], start, len(stack)})
	}
	for i := 0; i < len(src); {
		if len(stack) > 0 && stack[len(stack)-1] == '`' {
			switch {
			case strings.HasPrefix(src[i:], "${"):
				stack = append(stack, interpolation)
				i += 2
			case src[i] == '`':
				stack = stack[:len(stack)-1]
				emit(i, i+1)
				i++
			default:
				i++
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		start := i
		switch {
		case unicode.IsSpace(r):
			i += size
		case strings.HasPrefix(src[i:], "//"), r == '#':
			i = lineEnd(src, i)
		case r == '"':
			i = stringEnd(src, i)
			emit(start, i)
		case isIdentStart(r):
			i = identEnd(src, i+size)
			emit(start, i)
		case unicode.IsDigit(r):
			i = numberEnd(src, i)
			emit(start, i)
		case strings.ContainsRune("([{`", r):
			emit(start, i+1)
			stack = append(stack, src[i])
			i++
		case strings.ContainsRune(")]}", r):
			interpolated := false
			if len(stack) > 0 {
				interpolated = stack[len(stack)-1] == interpolation
				stack = stack[:len(stack)-1]
			}
			i++
			if !interpolated {
				emit(start, i)
			}
		default:
			i += size
			emit(start, i)
		}
	}
	return tokens, len(stack) > 0
}

func lineEnd(src string, i int) int {
	if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(src)
}

func stringEnd(src string, i int) int {
	for i++; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		case '\n':
			return i
		}
	}
	return len(src)
}

func identEnd(src string, i int) int {
	for i < len(src) {
		r, size := utf8.DecodeRuneInString(src[i:])
		if r == '\\' && i+1 < len(src) {
			_, escaped := utf8.DecodeRuneInString(src[i+1:])
			size += escaped
		} else if !isIdentPart(r) {
			break
		}
		i += size
	}
	return i
}

func numberEnd(src string, i int) int {
	for i < len(src) {
		r, size := utf8.DecodeRuneInString(src[i:])
		fraction := r == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9'
		if !fraction && !isIdentPart(r) {
			break
		}
		i += size
	}
	return i
}

var blockWords = []string{"function", "class", "enum", "service", "if", "while", "foreach", "lock", "do", "match"}

func Incomplete(src string) bool {
	tokens, open := scan(src)
	if open {
		return true
	}
	if len(tokens) == 0 {
		return strings.HasPrefix(strings.TrimSpace(src), "#")
	}
	last := tokens[len(tokens)-1]
	if strings.Contains("+-*/%&|^=,.<:!~", last.text) {
		return true
	}
	if last.text == ">" && len(tokens) > 1 && strings.Contains("=-", tokens[len(tokens)-2].text) {
		return true
	}
	return missingBlock(tokens)
}

func missingBlock(tokens []token) bool {
	if !slices.Contains(blockWords, tokens[leadWord(tokens)].text) {
		return false
	}
	for i, t := range tokens {
		if t.depth > 0 {
			continue
		}
		next := ""
		if i+1 < len(tokens) {
			next = tokens[i+1].text
		}
		if t.text == ";" || t.text == "{" && next != "|" || t.text == "=" {
			return false
		}
	}
	return true
}

func Unquote(name string) string { return strings.TrimPrefix(name, "'") }
