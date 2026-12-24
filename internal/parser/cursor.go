// Package parser converts a sequence of tokens into an abstract syntax tree
// (AST) representing a clinq query.
//
// For example, the query where(age >= 18).take(5) contains two stages. The
// first contains a comparison expression and the second contains a numeric
// literal.
//
// The parser determines how expressions are grouped, which arguments belong to
// each stage and the order of the stages.
//
// The compiler checks whether the stages, functions and operations are
// supported and whether their arguments are valid.
package parser

import (
	"errors"
	"slices"

	"github.com/ashscodes/clinq/internal/token"
)

// Cursor keeps track of the next token to be read by the parser.
//
// It allows the parser to inspect a token before deciding whether to consume
// it. Consuming a token moves the cursor forward.
//
// The cursor never advances beyond the end of the query.
type Cursor struct {
	index  int           // Position of the current token.
	tokens []token.Token // Tokens produced by the lexer.
}

// Advance returns the current token and moves to the next one. At [token.EOF],
// the cursor remains in place.
func (c *Cursor) Advance() token.Token {
	current := c.Peek()
	if current.Kind != token.EOF {
		c.index++
	}
	return current
}

// Expect checks that the current token has the required kind. If it matches,
// the token is returned and the cursor advances unless the token is
// [token.EOF].
//
// Otherwise, Expect returns an [Error] containing the supplied message and the
// current token's location. The cursor remains unchanged.
//
// Use Expect when a token is required, such as the closing parenthesis of a
// function call.
func (c *Cursor) Expect(kind token.Kind, message string) (token.Token, error) {
	current := c.Peek()
	if current.Kind != kind {
		return token.Token{}, &Error{
			Message: message,
			Span:    current.Span,
		}
	}
	return c.Advance(), nil
}

// Match reports whether the current token has the requested kind. A matching
// token is consumed unless it is [token.EOF].
//
// Use Match when a token is optional, such as a comma indicating that another
// argument follows.
func (c *Cursor) Match(kind token.Kind) bool {
	if c.Peek().Kind != kind {
		return false
	}

	c.Advance()
	return true
}

// Peek returns the current token without consuming it.
func (c *Cursor) Peek() token.Token {
	return c.tokens[c.index]
}

// NewCursor creates a [Cursor] over a copy of the supplied tokens. Later
// changes to the original slice do not affect the cursor.
//
// The sequence must end with exactly one [token.EOF] token. This allows the
// parser to recognise the end of the query without reading beyond the token
// slice.
func NewCursor(tokens []token.Token) (*Cursor, error) {
	if len(tokens) == 0 || tokens[len(tokens)-1].Kind != token.EOF {
		return nil, errors.New("parser: tokens must end with EOF")
	}

	for _, tok := range tokens[:len(tokens)-1] {
		if tok.Kind == token.EOF {
			return nil, errors.New("parser: EOF must be the final token")
		}
	}
	return &Cursor{tokens: slices.Clone(tokens)}, nil
}
