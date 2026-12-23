// Package parser provides the token cursor and syntax errors shared by the
// expression and pipeline parsers.
package parser

import (
	"errors"
	"slices"

	"github.com/ashscodes/clinq/internal/token"
)

// Cursor tracks the current position in a sequence of tokens. It allows the
// parser to inspect and consume tokens without advancing beyond the end of the
// query.
type Cursor struct {
	index  int
	tokens []token.Token
}

// Advance returns the current token and moves forward unless it is EOF.
func (c *Cursor) Advance() token.Token {
	current := c.Peek()
	if current.Kind != token.EOF {
		c.index++
	}
	return current
}

// Expect consumes and returns the current token if it matches the requested
// kind. Otherwise, it returns an error with the supplied message and the
// token's location, leaving the cursor unchanged.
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

// Match reports whether the current token matches the requested kind and
// consumes it if it does. Matching EOF leaves the cursor unchanged.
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

// NewCursor creates a cursor over a copy of the supplied tokens. Subsequent
// changes to the original slice do not affect the cursor.
//
// The token sequence must contain exactly one EOF token, which must appear at
// the end.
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
