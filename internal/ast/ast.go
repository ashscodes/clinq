// Package ast defines the abstract syntax tree (AST) used to represent a parsed
// clinq query before compilation.
package ast

import "github.com/ashscodes/clinq/internal/token"

// Expr is an expression in the query.
type Expr interface {
	// Span returns the location of the expression in the original query.
	Span() token.Span

	// exprNode restricts implementations of Expr to this package.
	exprNode()
}

// Binary represents an operation between two expressions, such as age >= 18 or
// price * quantity.
type Binary struct {
	Left     Expr
	Operator token.Token
	Range    token.Span
	Right    Expr
}

func (b *Binary) exprNode() {}

// Span returns the source range of the binary expression.
func (b *Binary) Span() token.Span {
	return b.Range
}

// Call represents a function call and its arguments, such as
// contains(name, "John").
type Call struct {
	Args  []Expr
	Name  token.Token
	Range token.Span
}

func (c *Call) exprNode() {}

// Span returns the source range including the closing parenthesis.
func (c *Call) Span() token.Span {
	return c.Range
}

// Field represents a field path, such as name or address.city.
type Field struct {
	Parts []string // Field names in the order they appear in the path.
	Range token.Span
}

func (f *Field) exprNode() {}

// Span returns the source range of the field.
func (f *Field) Span() token.Span {
	return f.Range
}

// Group represents an expression enclosed in parentheses.
type Group struct {
	Inner Expr
	Range token.Span
}

func (g *Group) exprNode() {}

// Span returns the source range including both parentheses.
func (g *Group) Span() token.Span {
	return g.Range
}

// Literal represents a number, string, boolean or null value as it appears in
// the original query.
type Literal struct {
	Kind  token.Kind
	Range token.Span
	Raw   string // Original text, including any quotes and escape sequences.
}

func (l *Literal) exprNode() {}

// Span returns the source range of the literal.
func (l *Literal) Span() token.Span {
	return l.Range
}

// Unary represents an operator applied to a single expression, such as !active
// or -price.
type Unary struct {
	Operand  Expr
	Operator token.Token
	Range    token.Span
}

func (u *Unary) exprNode() {}

// Span returns the source range of the unary expression.
func (u *Unary) Span() token.Span {
	return u.Range
}
