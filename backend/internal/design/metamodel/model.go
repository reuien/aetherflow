// Package metamodel defines the design vocabulary, independent of executable workflows.
package metamodel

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
type Constraint struct {
	ID   string `json:"id" yaml:"id"`
	Rule string `json:"rule" yaml:"rule"`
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
