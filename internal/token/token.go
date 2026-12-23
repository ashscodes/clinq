// Package token defines the tokens and source locations used when reading and
// parsing a clinq query.
package token

// Kind identifies the type of a token, such as an identifier, number or
// operator.
type Kind uint16

const (
	EOF Kind = iota // EOF marks the end of the query.
	Identifier
	Number
	String
	True
	False
	Null
	Dot
	Comma
	LeftParen
	RightParen
	Plus
	Minus
	Star
	Slash
	Percent
	EqualEqual
	NotEqual
	Less
	LessEqual
	Greater
	GreaterEqual
	Not
	AndAnd
	OrOr
)

// Position identifies a location in the original query.
type Position struct {
	Column int // Column number, starting at 1. Each rune counts as one column.
	Line   int // Line number, starting at 1.
	Offset int // Byte offset from the start of the query, starting at 0.
}

// Span identifies a range of text in the original query. It includes the start
// position and excludes the end position.
type Span struct {
	End   Position
	Start Position
}

// Token represents a single part of a query and its location in the original
// text.
type Token struct {
	Kind   Kind
	Lexeme string // The original text of the token, exactly as written.
	Span   Span
}
