package metamodel

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
)

type TypeKind string

const (
	String    TypeKind = "string"
	Boolean   TypeKind = "boolean"
	Integer   TypeKind = "integer"
	Number    TypeKind = "number"
	Reference TypeKind = "ref"
	List      TypeKind = "list"
)

type DataType struct {
	Kind  TypeKind  `json:"kind" yaml:"kind"`
	Ref   string    `json:"ref,omitempty" yaml:"ref,omitempty"`
	Items *DataType `json:"items,omitempty" yaml:"items,omitempty"`
}

// Enum preserves the scalar kind; the compiler checks it against the field.
type Enum []any

// Avoid silently rounding integer literals through the default float64 decoder.
func (e *Enum) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var values []any
	if err := d.Decode(&values); err != nil {
		return err
	}
	for i, v := range values {
		if n, ok := v.(json.Number); ok {
			if j, err := n.Int64(); err == nil {
				values[i] = j
				if int64(int(j)) == j {
					values[i] = int(j)
				}
				continue
			}
			f, err := n.Float64()
			if err != nil {
				return err
			}
			values[i] = f
		}
	}
	*e = values
	return nil
}

type Range struct {
	Min *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max *float64 `json:"max,omitempty" yaml:"max,omitempty"`
}
type Field struct {
	Name     string   `json:"name" yaml:"name"`
	Type     DataType `json:"type" yaml:"type"`
	Required bool     `json:"required" yaml:"required"`
	Enum     Enum     `json:"enum,omitempty" yaml:"enum,omitempty"`
	Range    *Range   `json:"range,omitempty" yaml:"range,omitempty"`
}
type Schema struct {
	Name   string  `json:"name" yaml:"name"`
	Fields []Field `json:"fields" yaml:"fields"`
}
type Operation struct {
	Name         string   `json:"name" yaml:"name"`
	Input        string   `json:"input" yaml:"input"`
	Output       string   `json:"output" yaml:"output"`
	Requirements []string `json:"requirements,omitempty" yaml:"requirements,omitempty"`
}

// ExportedName preserves the wire name except for the initial capital.
func (f Field) ExportedName() string {
	if f.Name == "" {
		return ""
	}
	return strings.ToUpper(f.Name[:1]) + f.Name[1:]
}

// Scalar normalizes JSON/YAML numeric representations for enum validation
// and generation. Strings and booleans are never coerced to numbers.
func (d DataType) Scalar(v any) (any, bool) {
	switch n := v.(type) {
	case string:
		return n, d.Kind == String && strings.TrimSpace(n) != ""
	case bool:
		return n, d.Kind == Boolean
	case int:
		return d.Scalar(int64(n))
	case int64:
		if d.Kind == Number {
			return float64(n), int64(float64(n)) == n
		}
		return n, d.Kind == Integer
	case float64:
		if math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, false
		}
		if d.Kind == Integer && math.Trunc(n) == n && math.Abs(n) <= 1<<53-1 {
			return int64(n), true
		}
		return n, d.Kind == Number
	}
	return nil, false
}
