package engine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ballerina-nutcracker/ballerina/decimal"
	"github.com/ballerina-nutcracker/ballerina/semtypes"
	"github.com/ballerina-nutcracker/ballerina/values"

	"github.com/snelusha/balrepl/internal/syntax"
)

func (v *Var) SetValue(cx semtypes.Context, declared semtypes.SemType, value values.BalValue) error {
	w := literalWriter{cx: cx, name: v.Name, enclosing: make(map[values.BalValue]bool)}
	var b strings.Builder
	if err := w.write(&b, value, declared); err != nil {
		return err
	}
	v.Setup, v.Literal = w.setup.String(), b.String()
	return nil
}

type literalWriter struct {
	cx        semtypes.Context
	name      string
	setup     strings.Builder
	helpers   int
	enclosing map[values.BalValue]bool
}

func (w *literalWriter) write(b *strings.Builder, v values.BalValue, expected semtypes.SemType) error {
	switch v := v.(type) {
	case nil, bool, int64, float64, string, *decimal.Decimal:
		b.WriteString(values.BalString(v, nil))
		return nil
	case *values.List:
		return w.structure(b, v, v.Type, semtypes.Intersect(expected, semtypes.List), func(b *strings.Builder) error {
			atomic := semtypes.ToListAtomicType(w.cx.Env(), v.Type)
			b.WriteByte('[')
			for i := range v.Len() {
				if i > 0 {
					b.WriteString(", ")
				}
				member := semtypes.Never
				if atomic != nil {
					member = atomic.MemberAtInnerVal(i)
				}
				if err := w.write(b, v.Get(i), member); err != nil {
					return err
				}
			}
			b.WriteByte(']')
			return nil
		})
	case *values.Map:
		return w.structure(b, v, v.Type, semtypes.Intersect(expected, semtypes.Mapping), func(b *strings.Builder) error {
			atomic := semtypes.ToMappingAtomicType(w.cx, v.Type)
			b.WriteByte('{')
			for i, key := range v.Keys() {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(values.BalString(key, nil) + ": ")
				field := semtypes.Never
				if atomic != nil {
					field = atomic.FieldInnerVal(key)
				}
				value, _ := v.Get(key)
				if err := w.write(b, value, field); err != nil {
					return err
				}
			}
			b.WriteByte('}')
			return nil
		})
	case values.XMLValue:
		return writeXML(b, v)
	default:
		return errors.New(kindOf(v))
	}
}

// A cast in v0.7.0 does not give a constructor its type, but a declaration does.
func (w *literalWriter) structure(b *strings.Builder, v values.BalValue, ty, expected semtypes.SemType, body func(*strings.Builder) error) error {
	if w.enclosing[v] {
		return errors.New("cyclic value")
	}
	w.enclosing[v] = true
	defer delete(w.enclosing, v)

	if semtypes.IsSameType(w.cx, ty, expected) {
		return body(b)
	}
	source, ok := TypeSource(w.cx, ty)
	if !ok {
		return body(b)
	}
	var helper strings.Builder
	if err := body(&helper); err != nil {
		return err
	}
	name := fmt.Sprintf("%s%s_%d", syntax.ReservedPrefix, syntax.Unquote(w.name), w.helpers)
	w.helpers++
	w.setup.WriteString(source + " " + name + " = " + helper.String() + ";\n")
	b.WriteString(name)
	return nil
}

// XML templates in v0.7.0 do not decode character references.
func writeXML(b *strings.Builder, v values.XMLValue) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("malformed xml value")
		}
	}()
	switch v.(type) {
	case *values.XMLElement:
		b.WriteString("<xml:Element>")
	case *values.XMLComment:
		b.WriteString("<xml:Comment>")
	case *values.XMLProcessingInstruction:
		b.WriteString("<xml:ProcessingInstruction>")
	case *values.XMLText:
		b.WriteString("<xml:Text>")
	}
	b.WriteString("checkpanic xml:fromString(" + values.BalString(v.XMLString(), nil) + ")")
	return nil
}

func kindOf(v values.BalValue) string {
	switch v.(type) {
	case *values.Error:
		return "error value"
	case *values.Function:
		return "function value"
	case *values.Object:
		return "object"
	case *values.Stream:
		return "stream"
	case *values.Future:
		return "future"
	case *values.TypeDesc:
		return "typedesc value"
	default:
		return fmt.Sprintf("%T value", v)
	}
}
