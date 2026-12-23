package ast

import "github.com/ashscodes/clinq/internal/token"

// Pipeline represents a complete query, with its stages in the order they
// appear in the original text.
type Pipeline struct {
	Range  token.Span
	Stages []Stage
}

// Stage represents a single operation in a pipeline, such as where(age >= 18)
// or take(10).
type Stage struct {
	Args  []Expr
	Name  token.Token
	Range token.Span
}
