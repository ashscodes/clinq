package core

import (
	"slices"

	"github.com/ashscodes/clinq/internal/token"
)

// ResultKind identifies the kind of result produced by a plan.
type ResultKind uint8

const (
	// Records indicates that a plan produces records.
	Records ResultKind = iota + 1
)

// StepKind identifies a pipeline transformation.
type StepKind uint8

const (
	Filter StepKind = iota + 1
	Project
	Limit
)

// Plan holds an ordered sequence of compiled steps.
type Plan struct {
	steps []Step
}

// ResultKind returns the kind of result produced by the plan.
func (p *Plan) ResultKind() ResultKind {
	return Records
}

// Steps returns a snapshot of the plan's steps.
func (p *Plan) Steps() []Step {
	return cloneSteps(p.steps)
}

// Projection describes one output field and its evaluator.
type Projection struct {
	Eval EvalFunc
	Name string
}

// Step describes one compiled pipeline transformation.
type Step struct {
	Limit      int64
	Kind       StepKind
	Predicate  EvalFunc
	Projection []Projection
	Span       token.Span
}

// NewPlan creates a plan with its own copies of the step slices.
func NewPlan(steps []Step) *Plan {
	return &Plan{
		steps: cloneSteps(steps),
	}
}

func cloneSteps(steps []Step) []Step {
	cloned := slices.Clone(steps)
	for i := range cloned {
		cloned[i].Projection = slices.Clone(cloned[i].Projection)
	}
	return cloned
}
