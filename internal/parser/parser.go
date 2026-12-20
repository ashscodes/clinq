package parser

import (
	"errors"
	"slices"

	"github.com/ashscodes/clinq/internal/token"
)

// Cursor reads tokens without advancing past EOF.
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

// Expect consumes and returns a token of the requested kind. On mismatch, it
// returns an error without consuming the token.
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

// Match consumes the current token if its kind matches. At EOF, matching EOF
// returns true without advancing.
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

// NewCursor creates a cursor over a copy of a successful lexer result.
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
