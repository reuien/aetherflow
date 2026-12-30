// Package metamodel defines the design vocabulary, independent of executable workflows.
package metamodel

import (
	"errors"
	"strings"
)

type NodeKind string

const (
	ExternalEntity NodeKind = "external_entity"
	Module         NodeKind = "module"
	Process        NodeKind = "process"
	DataStore      NodeKind = "data_store"
	Interface      NodeKind = "interface"
	Decision       NodeKind = "decision"
)

func (k NodeKind) Valid() bool {
	switch k {
	case ExternalEntity, Module, Process, DataStore, Interface, Decision:
		return true
	}
	return false
}

type EdgeKind string

const (
	DataFlow    EdgeKind = "data_flow"
	ControlFlow EdgeKind = "control_flow"
	Dependency  EdgeKind = "dependency"
	Invocation  EdgeKind = "invocation"
	Composition EdgeKind = "composition"
)

func (k EdgeKind) Valid() bool {
	switch k {
	case DataFlow, ControlFlow, Dependency, Invocation, Composition:
		return true
	}
	return false
}

type Direction string

const (
	Input  Direction = "in"
	Output Direction = "out"
)

type Port struct {
	ID        string    `json:"id" yaml:"id"`
	Direction Direction `json:"direction" yaml:"direction"`
	Type      string    `json:"type" yaml:"type"`
	Contract  string    `json:"contract,omitempty" yaml:"contract,omitempty"`
}
type Contract struct {
	ID          string `json:"id" yaml:"id"`
	Type        string `json:"type" yaml:"type"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}
type Operator string

const (
	Equal        Operator = "eq"
	NotEqual     Operator = "ne"
	Less         Operator = "lt"
	Greater      Operator = "gt"
	LessEqual    Operator = "lte"
	GreaterEqual Operator = "gte"
)

// IsIntegerBound identifies integer comparisons for typed behavior rules.
func (op Operator) IsIntegerBound() bool {
	return op == Greater || op == Less || op == LessEqual || op == GreaterEqual
}

// Condition declares a comparison, never executable code. The right side
// is either a literal or a field reference, never both.
type Condition struct {
	Field      string   `json:"field" yaml:"field"`
	Operator   Operator `json:"operator" yaml:"operator"`
	Value      string   `json:"value,omitempty" yaml:"value,omitempty"`
	OtherField string   `json:"other_field,omitempty" yaml:"other_field,omitempty"`
}

func (c Condition) Validate() error {
	if strings.TrimSpace(c.Field) == "" || c.Field != strings.TrimSpace(c.Field) {
		return errors.New("请填写无首尾空格的比较字段")
	}
	if c.Operator != Equal && c.Operator != NotEqual && !c.Operator.IsIntegerBound() {
		return errors.New("比较操作符须为 eq、ne、lt、gt、lte 或 gte")
	}
	if (c.Value == "") == (c.OtherField == "") || (c.Value != "" && strings.TrimSpace(c.Value) == "") {
		return errors.New("请在 value 和 other_field 中指定且仅指定一个非空值")
	}
	if c.OtherField != strings.TrimSpace(c.OtherField) || c.Field == c.OtherField {
		return errors.New("请指定与左侧不同且无首尾空格的比较字段")
	}
	return nil
}

type Constraint struct {
	Condition *Condition `json:"condition,omitempty" yaml:"condition,omitempty"`
	ID        string     `json:"id" yaml:"id"`
	Rule      string     `json:"rule" yaml:"rule"`
}
type Node struct {
	ID          string       `json:"id" yaml:"id"`
	Kind        NodeKind     `json:"kind" yaml:"kind"`
	Name        string       `json:"name" yaml:"name"`
	Ports       []Port       `json:"ports,omitempty" yaml:"ports,omitempty"`
	Constraints []Constraint `json:"constraints,omitempty" yaml:"constraints,omitempty"`
}
type Endpoint struct {
	Node string `json:"node" yaml:"node"`
	Port string `json:"port,omitempty" yaml:"port,omitempty"`
}
type Edge struct {
	ID          string       `json:"id" yaml:"id"`
	Kind        EdgeKind     `json:"kind" yaml:"kind"`
	From        Endpoint     `json:"from" yaml:"from"`
	To          Endpoint     `json:"to" yaml:"to"`
	Label       string       `json:"label,omitempty" yaml:"label,omitempty"`
	Constraints []Constraint `json:"constraints,omitempty" yaml:"constraints,omitempty"`
}
