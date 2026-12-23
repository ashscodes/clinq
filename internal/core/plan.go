package core

import (
	"slices"

	"github.com/ashscodes/clinq/internal/token"
)

// ResultKind identifies the form of output produced by a query.
type ResultKind uint8

const (
	// Records indicates that a query produces zero or more records.
	Records ResultKind = iota + 1
)

// StepKind identifies the operation performed by a compiled step.
type StepKind uint8

const (
	// Filter keeps records that satisfy a predicate.
	Filter StepKind = iota + 1

	// Project creates a new record containing the selected fields.
	Project

	// Limit forwards up to a specified number of records.
	Limit

	// Offset skips a specified number of records before forwarding the rest.
	Offset
)

// Plan represents a compiled query as an ordered sequence of steps. A plan can
// be reused across multiple concurrent executions.
type Plan struct {
	steps []Step
}

// ResultKind returns the kind of result produced by the plan.
func (p *Plan) ResultKind() ResultKind {
	return Records
}

// Steps returns a copy of the plan's steps and their projections. Changes to
// the returned slices do not affect the original plan.
func (p *Plan) Steps() []Step {
	return cloneSteps(p.steps)
}

// Projection defines the name of an output field and the expression used to
// obtain its value.
type Projection struct {
	Eval EvalFunc
	Name string
}

// Step represents a single compiled operation in a query. Its kind determines
// which fields are used during execution.
type Step struct {
	Limit      int64        // Number of records to forward or skip.
	Kind       StepKind     // Operation performed by this step.
	Predicate  EvalFunc     // Expression used to decide whether to keep a record.
	Projection []Projection // Fields included in each projected record.
	Span       token.Span   // Location of the stage in the original query.
}

// NewPlan creates a reusable plan from the supplied steps. It copies the steps
// and their projections so that subsequent changes to the original slices do
// not affect the plan.
func NewPlan(steps []Step) *Plan {
	return &Plan{
		steps: cloneSteps(steps),
	}
}

// cloneSteps copies the steps and their projection slices. Compiled evaluators
// are shared between copies.
func cloneSteps(steps []Step) []Step {
	cloned := slices.Clone(steps)
	for i := range cloned {
		cloned[i].Projection = slices.Clone(cloned[i].Projection)
	}
	return cloned
}
