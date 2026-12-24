package core

import (
	"slices"

	"github.com/ashscodes/clinq/internal/token"
)

// ResultKind indicates whether a query produces a sequence of records or a
// single value.
type ResultKind uint8

const (
	// Records indicates that a query produces zero or more records, as with
	// where(active) or take(5).
	Records ResultKind = iota + 1

	// Value indicates that a query produces a single result, as with count() or
	// first().
	Value
)

// StepKind identifies the operation a step performs on the records passing
// through a query.
type StepKind uint8

const (
	// Filter keeps records that match a condition.
	Filter StepKind = iota + 1

	// Project creates a new record containing the selected fields.
	Project

	// Limit forwards up to a specified number of records.
	Limit

	// Offset skips a specified number of records before forwarding the rest.
	Offset

	// SortAscending orders records from the smallest key to the largest,
	// preserving the original order of records with equal keys.
	SortAscending

	// SortDescending orders records from the largest key to the smallest,
	// preserving the original order of records with equal keys.
	SortDescending
)

// TerminalKind identifies the final operation that turns a sequence of records
// into a single result.
type TerminalKind uint8

const (
	// Count returns the number of records, or zero if there are none.
	Count TerminalKind = iota + 1

	// First returns the first record, or nil if there are none.
	First

	// Last returns the last record, or nil if there are none.
	Last

	// Min returns the smallest key, or nil if there are no records.
	Min

	// Max returns the largest key, or nil if there are no records.
	Max

	// MinBy returns the first record with the smallest key, or nil if there are
	// no records.
	MinBy

	// MaxBy returns the first record with the largest key, or nil if there are
	// no records.
	MaxBy
)

// Plan describes the operations needed to execute a compiled query.
//
// Steps are performed in the order they appear in the query. An optional
// terminal operation produces a single result.
//
// For example, the query:
//
//	where(age >= 18).take(5).count()
//
// contains a Filter step, a Limit step and a Count terminal operation.
//
// A plan can be reused and shared between concurrent executions. Each execution
// maintains its own progress and results.
type Plan struct {
	steps    []Step
	terminal *Terminal
}

// ResultKind returns Value if the plan has a terminal operation and Records
// otherwise. A nil plan returns zero.
func (p *Plan) ResultKind() ResultKind {
	if p == nil {
		return 0
	}

	if p.terminal != nil {
		return Value
	}

	return Records
}

// Steps returns a copy of the plan's steps and their projections. Changes to
// the returned slices do not affect the original plan.
func (p *Plan) Steps() []Step {
	return cloneSteps(p.steps)
}

// Terminal returns a copy of the plan's final operation. The boolean reports
// whether the plan has a terminal operation.
func (p *Plan) Terminal() (Terminal, bool) {
	if p == nil || p.terminal == nil {
		return Terminal{}, false
	}
	return *p.terminal, true
}

// Projection describes a field to include in a new record.
//
// For example, select(address.city) reads the nested city value and includes it
// in the result under the name "city".
type Projection struct {
	Eval EvalFunc // Reads the value from the input record.
	Name string   // Name of the field in the output record.
}

// Step describes a single operation in a compiled query.
//
// The kind of operation determines which fields are used. For example,  a
// Filter uses Predicate to decide whether to keep a record, while a Limit uses
// Limit to determine how many records to forward.
type Step struct {
	Limit      int64        // Number of records to forward or skip.
	Key        EvalFunc     // Calculates the value used to sort each record.
	Kind       StepKind     // Operation performed by this step.
	Predicate  EvalFunc     // Expression used to decide whether to keep a record.
	Projection []Projection // Fields to include in the new record.
	Span       token.Span   // Location of the stage in the original query.
}

// Terminal describes the final operation of a query that produces a single
// result.
//
// For example, min(age) returns the smallest age, while minBy(age) returns the
// record containing that age.
type Terminal struct {
	Key  EvalFunc     // Calculates the value compared by min, max, minBy and maxBy.
	Kind TerminalKind // Operation used to produce the final result.
	Span token.Span   // Location of the operation in the original query.
}

// NewPlan creates a reusable plan from the supplied steps. It copies the steps
// and their projections so that subsequent changes to the original slices do
// not affect the plan.
func NewPlan(steps []Step) *Plan {
	return &Plan{
		steps: cloneSteps(steps),
	}
}

// NewTerminalPlan creates a reusable plan that produces a single result.
//
// It copies the supplied steps, their projections and the terminal operation so
// that later changes to the originals do not affect the plan.
func NewTerminalPlan(steps []Step, terminal Terminal) *Plan {
	return &Plan{
		steps:    cloneSteps(steps),
		terminal: &terminal,
	}
}

// cloneSteps copies the steps and their projection slices. Compiled evaluators
// are shared between copies.
func cloneSteps(steps []Step) []Step {
	cloned := slices.Clone(steps)

	// Copying a step still leaves its projection slice pointing to the original
	// data. Copy that slice separately so changes to one plan cannot affect
	// another.
	for i := range cloned {
		cloned[i].Projection = slices.Clone(cloned[i].Projection)
	}
	return cloned
}
