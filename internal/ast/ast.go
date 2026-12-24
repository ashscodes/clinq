// Package ast defines the abstract syntax tree (AST) used to represent a clinq
// query.
//
// An abstract syntax tree describes how the different parts of a query relate
// to one another.
//
// The query where(age >= 18).select(name) produces a structure similar to the
// following:
//
//	Pipeline
//	├── Stage: where
//	│   └── Binary: >=
//	│       ├── Field: age
//	│       └── Literal: 18
//	└── Stage: select
//	    └── Field: name
//
// The parser builds this structure from the tokens produced by the lexer. The
// compiler then uses it to prepare the query for execution.
package ast

import "github.com/ashscodes/clinq/internal/token"

// Expr represents an expression within a query.
//
// An expression can be a field, a literal value, a function call or a
// combination of other expressions.
type Expr interface {
	// Span returns the location of the expression in the original query.
	Span() token.Span

	// exprNode marks a type as an expression. Because this method is
	// unexported, other packages cannot implement Expr directly by defining
	// their own method with the same name.
	exprNode()
}

// Binary represents an operation involving two expressions.
//
// For example, in age >= 18, the left expression is the field age, the operator
// is >= and the right expression is the number 18.
//
// Either side can itself contain another expression.
type Binary struct {
	Left     Expr        // Expression before the operator.
	Operator token.Token // Operator applied to both expressions.
	Range    token.Span  // Location of the complete expression.
	Right    Expr        // Expression after the operator.
}

func (b *Binary) exprNode() {}

// Span returns the source range of the binary expression.
func (b *Binary) Span() token.Span {
	return b.Range
}

// Call represents a function call within an expression.
//
// For example, contains(name, "John") calls the contains function with two
// arguments, a field and a string literal.
//
// Function arguments can themselves be expressions or other function calls.
type Call struct {
	Args  []Expr      // Arguments in the order they were supplied.
	Name  token.Token // Name of the function.
	Range token.Span  // Location of the complete function call.
}

func (c *Call) exprNode() {}

// Span returns the source range including the closing parenthesis.
func (c *Call) Span() token.Span {
	return c.Range
}

// Field represents a named value in a record.
//
// A field can refer directly to a value, such as name, or follow a path through
// nested objects, such as address.city.
//
// The path address.city is stored as two parts, "address" and "city".
type Field struct {
	Parts []string   // Field names in the order they appear in the path.
	Range token.Span // Location of the complete field path.
}

func (f *Field) exprNode() {}

// Span returns the source range of the field.
func (f *Field) Span() token.Span {
	return f.Range
}

// Group represents an expression enclosed in parentheses.
//
// Parentheses allow an expression to be evaluated before the surrounding
// operations. For example, in (price + tax) * quantity, the addition is
// performed before the multiplication.
type Group struct {
	Inner Expr       // Expression inside the parentheses.
	Range token.Span // Location including both parentheses.
}

func (g *Group) exprNode() {}

// Span returns the source range including both parentheses.
func (g *Group) Span() token.Span {
	return g.Range
}

// Literal represents a value written directly into a query, such as 42, 3.14,
// "Alice", true or null.
//
// The original text is preserved so that the compiler can convert it to the
// appropriate Go value and report any conversion errors at the correct
// location.
type Literal struct {
	Kind  token.Kind // Type of literal.
	Range token.Span // Location in the original query.
	Raw   string     // Original text, including quotes and escape sequences.
}

func (l *Literal) exprNode() {}

// Span returns the source range of the literal.
func (l *Literal) Span() token.Span {
	return l.Range
}

// Pipeline represents a complete query as an ordered sequence of [Stage]
// values. For example, the query:
//
//	where(age >= 18).select(name).take(5)
//
// contains three stages, where, select and take, in that order.
//
// The compiler checks that each stage is supported and that its arguments are
// valid.
type Pipeline struct {
	Range  token.Span // Location of the complete query.
	Stages []Stage    // Stages in the order they appear in the query.
}

// Stage represents a single operation in a [Pipeline].
//
// For example, in where(contains(name, "John")), where is the stage and
// contains(name, "John") is its argument, represented by a [Call].
//
// A stage may have no arguments, as with count(), or several arguments, as with
// select(name, age).
type Stage struct {
	Args  []Expr      // Arguments supplied to the stage.
	Name  token.Token // Name of the stage.
	Range token.Span  // Location of the complete stage.
}

// Unary represents an operator applied to a single expression.
//
// For example, !active reverses a boolean value, while -price reverses the sign
// of a number.
type Unary struct {
	Operand  Expr        // Expression the operator applies to.
	Operator token.Token // Operator to apply.
	Range    token.Span  // Location of the complete expression.
}

func (u *Unary) exprNode() {}

// Span returns the source range of the unary expression.
func (u *Unary) Span() token.Span {
	return u.Range
}
