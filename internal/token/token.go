package token

// Kind identifies the lexical category of a token.
type Kind uint16

const (
	EOF Kind = iota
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

// Position identifies a location in the original source.
type Position struct {
	Column int // One-based Unicode scalar count; tabs count as one.
	Line   int // One-based line number.
	Offset int // Zero-based byte offset.
}

// Span identifies a half-open range in the original source.
type Span struct {
	End   Position // Exclusive.
	Start Position // Inclusive.
}

// Token represents a source lexeme and its location.
type Token struct {
	Kind   Kind
	Lexeme string
	Span   Span
}
