package ast

import "github.com/ashscodes/clinq/internal/token"

// Pipeline represents an ordered chain of stages.
type Pipeline struct {
	Range  token.Span
	Stages []Stage
}

// Stage represents one named stage and its expression arguments.
type Stage struct {
	Args  []Expr
	Name  token.Token
	Range token.Span
}
