package parser

import (
	"errors"
	"testing"

	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/token"
)

func TestCursor(t *testing.T) {
	tokens, err := lexer.Lex("a,b")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	first := c.Peek()
	second := c.Peek()

	if first != tokens[0] || second != tokens[0] {
		t.Fatal("Peek changed the current token")
	}

	if c.Advance() != tokens[0] || c.Peek() != tokens[1] {
		t.Fatal("Advance did not move to the comma")
	}

	if c.Match(token.Dot) || c.Peek() != tokens[1] {
		t.Fatal("failed Match changed the current token")
	}

	if !c.Match(token.Comma) || c.Peek() != tokens[2] {
		t.Fatal("Match did not consume the comma")
	}

	_, err = c.Expect(token.RightParen, "expected closing parenthesis")

	var parseErr *Error
	if !errors.As(err, &parseErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if parseErr.Span != tokens[2].Span || c.Peek() != tokens[2] {
		t.Fatal("failed Expect used the wrong span or consumed the token")
	}

	got, err := c.Expect(token.Identifier, "expected identifier")
	if err != nil {
		t.Fatal(err)
	}

	if got != tokens[2] {
		t.Fatalf("got %+v, want %+v", got, tokens[2])
	}

	// Once the cursor reaches EOF, repeated reads must stay there so the
	// parser can safely check for more tokens.
	first = c.Advance()
	second = c.Advance()

	if first != tokens[3] || second != tokens[3] || c.Peek() != tokens[3] {
		t.Fatal("cursor did not stay at EOF")
	}

	firstMatch := c.Match(token.EOF)
	secondMatch := c.Match(token.EOF)

	if !firstMatch || !secondMatch || c.Peek() != tokens[3] {
		t.Fatal("matching EOF did not leave the cursor at EOF")
	}
}

func TestCursorCopiesTokens(t *testing.T) {
	tokens, err := lexer.Lex("a")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	// Replace a token in the original slice. If the cursor still shares that
	// slice, it will see a number instead of the original name.
	want := tokens[0]
	tokens[0] = token.Token{
		Kind:   token.Number,
		Lexeme: "123",
	}

	if c.Peek() != want {
		t.Fatalf("got %+v, want original token %+v", c.Peek(), want)
	}
}

func TestNewCursorRejectsInvalidTokens(t *testing.T) {
	tests := [][]token.Token{
		nil,
		{
			{Kind: token.Identifier},
		},
		{
			{Kind: token.EOF},
			{Kind: token.Identifier},
			{Kind: token.EOF},
		},
	}

	for _, tokens := range tests {
		c, err := NewCursor(tokens)
		if err == nil || c != nil {
			t.Fatalf("NewCursor(%+v) = %v, %v; want nil cursor and error", tokens, c, err)
		}
	}
}
