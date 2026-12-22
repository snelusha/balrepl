package engine

import (
	"regexp"
	"strings"

	"github.com/ballerina-nutcracker/ballerina/semtypes"
)

const maxTypeDepth = 12

var (
	plainName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

	singletons = func() *regexp.Regexp {
		const literal = `(?:"(?:[^"\\]|\\["\\nrt])*"|-?[0-9]+(?:\.[0-9]+)?d?|true|false)`
		return regexp.MustCompile(`^` + literal + `(\|` + literal + `)*$`)
	}()
)

func TypeSource(cx semtypes.Context, ty semtypes.SemType) (string, bool) {
	return typeSource(cx, ty, 0)
}

func typeSource(cx semtypes.Context, ty semtypes.SemType, depth int) (string, bool) {
	if depth > maxTypeDepth {
		return "", false
	}
	switch {
	case semtypes.IsSameType(cx, ty, semtypes.Any):
		return "any", true
	case semtypes.IsSameType(cx, ty, semtypes.CreateAnydata(cx)):
		return "anydata", true
	case semtypes.IsSameType(cx, ty, semtypes.CreateJSON(cx)):
		return "json", true
	}

	var parts []string
	covered := semtypes.Never
	for _, basic := range []struct {
		name string
		ty   semtypes.SemType
	}{
		{"()", semtypes.Nil},
		{"boolean", semtypes.Boolean},
		{"int", semtypes.Int},
		{"float", semtypes.Float},
		{"decimal", semtypes.Decimal},
		{"string", semtypes.String},
		{"xml", semtypes.XML},
		{"error", semtypes.Error},
	} {
		covered = semtypes.Union(covered, basic.ty)
		part := semtypes.Intersect(ty, basic.ty)
		if semtypes.IsEmpty(cx, part) {
			continue
		}
		if semtypes.IsSameType(cx, part, semtypes.Byte) {
			parts = append(parts, "byte")
			continue
		}
		if semtypes.IsSameType(cx, part, basic.ty) {
			parts = append(parts, basic.name)
			continue
		}
		exact := semtypes.ToString(cx, part)
		m := singletons.FindStringSubmatch(exact)
		switch {
		case m != nil && (m[1] != "" || depth > 0):
			parts = append(parts, exact)
		case depth > 0:
			return "", false
		default:
			parts = append(parts, basic.name)
		}
	}

	for _, structure := range []struct {
		ty     semtypes.SemType
		render func(semtypes.Context, semtypes.SemType, int) (string, bool)
	}{
		{semtypes.List, listSource},
		{semtypes.Mapping, mappingSource},
	} {
		covered = semtypes.Union(covered, structure.ty)
		part := semtypes.Intersect(ty, structure.ty)
		if semtypes.IsEmpty(cx, part) {
			continue
		}
		source, ok := structure.render(cx, part, depth+1)
		if !ok {
			return "", false
		}
		parts = append(parts, source)
	}
	if len(parts) == 0 || !semtypes.IsSubtype(cx, ty, covered) {
		return "", false
	}
	return strings.Join(parts, "|"), true
}

func listSource(cx semtypes.Context, ty semtypes.SemType, depth int) (string, bool) {
	atomic := semtypes.ToListAtomicType(cx.Env(), ty)
	if atomic == nil {
		return "", false
	}
	rest := atomic.Rest()
	n := atomic.FixedLength()
	if n == 0 && semtypes.IsNever(rest) {
		return "anydata[0]", true
	}
	if !semtypes.IsNever(rest) && !mutable(atomic.MemberAt(n)) {
		return "", false
	}
	if n == 0 && !semtypes.IsNever(rest) {
		member, ok := typeSource(cx, rest, depth)
		return grouped(member) + "[]", ok
	}
	const maxMembers = 64
	if n > maxMembers {
		return "", false
	}
	var members []string
	for i := range n {
		member, ok := typeSource(cx, atomic.MemberAtInnerVal(i), depth)
		if !ok || !mutable(atomic.MemberAt(i)) {
			return "", false
		}
		members = append(members, member)
	}
	if !semtypes.IsNever(rest) {
		member, ok := typeSource(cx, rest, depth)
		if !ok {
			return "", false
		}
		members = append(members, member+"...")
	}
	return "[" + strings.Join(members, ", ") + "]", true
}

func mappingSource(cx semtypes.Context, ty semtypes.SemType, depth int) (string, bool) {
	atomic := semtypes.ToMappingAtomicType(cx, ty)
	if atomic == nil {
		return "", false
	}
	rest := atomic.Rest()
	restSource := ""
	if !semtypes.IsNever(rest) {
		var ok bool
		if restSource, ok = typeSource(cx, rest, depth); !ok || !mutable(atomic.FieldCell(noField)) {
			return "", false
		}
		if len(atomic.FieldNames()) == 0 {
			return "map<" + restSource + ">", true
		}
	}
	var b strings.Builder
	b.WriteString("record {| ")
	for _, name := range atomic.FieldNames() {
		field, ok := typeSource(cx, atomic.FieldInnerVal(name), depth)
		if !ok || !plainName.MatchString(name) {
			return "", false
		}
		if !mutable(atomic.FieldCell(name)) {
			b.WriteString("readonly ")
		}
		b.WriteString(field + " '" + name)
		if atomic.IsOptional(cx, name) {
			b.WriteByte('?')
		}
		b.WriteString("; ")
	}
	if restSource != "" {
		b.WriteString(restSource + "...; ")
	}
	b.WriteString("|}")
	return b.String(), true
}

// noField is not a valid name, so its cell is that of the rest fields.
const noField = "\x00"

func mutable(cell semtypes.SemType) bool {
	return semtypes.CellMut(cell) != semtypes.CellMutabilityNone
}

func grouped(source string) string {
	if strings.ContainsAny(source, "|&") && !strings.HasPrefix(source, "record {|") || strings.Contains(source, "|}|") {
		return "(" + source + ")"
	}
	return source
}
