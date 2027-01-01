package metamodel

import (
	"bytes"
	"encoding/json"
	"strconv"
)

type EffectKind string

const (
	Assign EffectKind = "assign"
	Emit   EffectKind = "emit"
	Reject EffectKind = "reject"
)

type ArithmeticOperator string

const (
	Add ArithmeticOperator = "add"
	Sub ArithmeticOperator = "sub"
	Mul ArithmeticOperator = "mul"
	Mod ArithmeticOperator = "mod" // Nonzero remainder has the dividend's sign.
	Div ArithmeticOperator = "div" // Signed integer quotient truncated toward zero.
)

// IntegerLiteral recognizes signed decimal int64 operands without converting
// through floating point. Scoped field references always start with a letter.
func IntegerLiteral(raw string) (int64, bool) {
	if raw == "" || (raw[0] != '+' && raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	return n, err == nil
}

// Expression operands are snapshot field references or decimal integer strings.
type Expression struct {
	// LeftExpression replaces Left and must itself be flat.
	LeftExpression *Expression        `json:"left_expression,omitempty" yaml:"left_expression,omitempty"`
	Operator       ArithmeticOperator `json:"operator" yaml:"operator"`
	Left           string             `json:"left,omitempty" yaml:"left,omitempty"`
	Right          string             `json:"right" yaml:"right"`
}

// Operations returns the bounded evaluation order. The compiler rejects deeper trees.
func (x *Expression) Operations() []*Expression {
	if x.LeftExpression != nil {
		return []*Expression{x.LeftExpression, x}
	}
	return []*Expression{x}
}

type Effect struct {
	Expression *Expression   `json:"expression,omitempty" yaml:"expression,omitempty"`
	ID         string        `json:"id" yaml:"id"`
	Kind       EffectKind    `json:"kind" yaml:"kind"`
	Target     string        `json:"target,omitempty" yaml:"target,omitempty"`
	Source     *EffectSource `json:"source,omitempty" yaml:"source,omitempty"`
	Code       string        `json:"code,omitempty" yaml:"code,omitempty"`
	OnFailure  string        `json:"on_failure,omitempty" yaml:"on_failure,omitempty"`
}

type EffectSource struct {
	Field string `json:"field,omitempty" yaml:"field,omitempty"`
	Value any    `json:"value,omitempty" yaml:"value,omitempty"`
}

// Preserve integer literals beyond the exact range of float64.
func (s *EffectSource) UnmarshalJSON(raw []byte) error {
	type source EffectSource
	var v source
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return err
	}
	if n, ok := v.Value.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			v.Value = i
		} else {
			f, err := n.Float64()
			if err != nil {
				return err
			}
			v.Value = f
		}
	}
	*s = EffectSource(v)
	return nil
}
