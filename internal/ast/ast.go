package ast

import "github.com/ashscodes/clinq/internal/token"

// Expr is an expression in the query.
type Expr interface {
	Span() token.Span
	exprNode()
}

// Binary represents an operation with left and right operands.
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

// Call represents a named function call and its arguments.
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

// Field represents a field path.
type Field struct {
	Parts []string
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

// Literal represents a literal with its original spelling.
type Literal struct {
	Kind  token.Kind
	Range token.Span
	Raw   string
}

func (l *Literal) exprNode() {}

// Span returns the source range of the literal.
func (l *Literal) Span() token.Span {
	return l.Range
}

// Unary represents an operator and its operand.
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
