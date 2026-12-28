package metamodel

// The phase determines which snapshot a constraint may read.
type Guard = Constraint
type Precondition = Constraint
type Postcondition = Constraint

type State struct {
	ID       string `json:"id" yaml:"id"`
	Initial  bool   `json:"initial,omitempty" yaml:"initial,omitempty"`
	Terminal bool   `json:"terminal,omitempty" yaml:"terminal,omitempty"`
}

type Transition struct {
	Effects        []Effect        `json:"effects,omitempty" yaml:"effects,omitempty"`
	ID             string          `json:"id" yaml:"id"`
	From           string          `json:"from" yaml:"from"`
	To             string          `json:"to" yaml:"to"`
	Event          string          `json:"event,omitempty" yaml:"event,omitempty"`
	Operation      string          `json:"operation,omitempty" yaml:"operation,omitempty"`
	Guards         []Guard         `json:"guards,omitempty" yaml:"guards,omitempty"`
	Preconditions  []Precondition  `json:"preconditions,omitempty" yaml:"preconditions,omitempty"`
	Postconditions []Postcondition `json:"postconditions,omitempty" yaml:"postconditions,omitempty"`
}

func (t Transition) Trigger() string {
	if t.Event != "" {
		return t.Event
	}
	return t.Operation
}

func (t Transition) Rules() []Constraint {
	rules := append([]Constraint(nil), t.Guards...)
	rules = append(rules, t.Preconditions...)
	return append(rules, t.Postconditions...)
}

// An empty State applies to the initial snapshot and every subsequent state.
type Invariant struct {
	Constraint `yaml:",inline"`
	State      string `json:"state,omitempty" yaml:"state,omitempty"`
}

type Behavior struct {
	Schema      string       `json:"schema" yaml:"schema"`
	States      []State      `json:"states" yaml:"states"`
	Transitions []Transition `json:"transitions" yaml:"transitions"`
	Invariants  []Invariant  `json:"invariants,omitempty" yaml:"invariants,omitempty"`
}
