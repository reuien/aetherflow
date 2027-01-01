package metamodel

import (
	"bytes"
	"encoding/json"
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

// Expression reads two integer fields from the immutable event snapshot.
type Expression struct {
	Operator ArithmeticOperator `json:"operator" yaml:"operator"`
	Left     string             `json:"left" yaml:"left"`
	Right    string             `json:"right" yaml:"right"`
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
