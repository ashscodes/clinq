// Package token defines the individual parts of a clinq query and their
// locations within the original text.
//
// For example, the expression age >= 18 contains three tokens: the identifier
// age, the operator >= and the number 18.
//
// The lexer produces these tokens, and the parser uses them to understand the
// structure of the query.
package token

// Kind identifies the type of a [Token], such as an identifier,
// number or operator.
type Kind uint16

const (
	EOF Kind = iota // Marks the end of the query.

	// Identifiers and literal values.
	Identifier
	Number
	String
	True
	False
	Null

	// Punctuation.
	Dot        // .
	Comma      // ,
	LeftParen  // (
	RightParen // )

	// Arithmetic operators.
	Plus    // +
	Minus   // -
	Star    // *
	Slash   // /
	Percent // %

	// Comparison operators.
	EqualEqual   // ==
	NotEqual     // !=
	Less         // <
	LessEqual    // <=
	Greater      // >
	GreaterEqual // >=

	// Logical operators.
	Not    // !
	AndAnd // &&
	OrOr   // ||
)

// Position identifies a location in the original query.
//
// Line and column numbers are used when reporting errors. The byte offset
// allows the original text to be located directly.
//
// A Unicode character can occupy multiple bytes while counting as a single
// column.
type Position struct {
	Column int // Column number, starting at 1. Each rune counts as one column.
	Line   int // Line number, starting at 1.
	Offset int // Byte offset from the start of the query, starting at 0.
}

// Span identifies a range of text in the original query.
//
// Start points to the first character in the range. End points immediately
// after the last character.
//
// The original text can be retrieved using:
//
//	source[span.Start.Offset:span.End.Offset]
type Span struct {
	End   Position
	Start Position
}

// Token represents a single part of a query, including its type, original text
// and location.
//
// For example, the >= operator has the kind [GreaterEqual] and the lexeme ">=".
type Token struct {
	Kind   Kind   // Type of token.
	Lexeme string // Original text of the token, exactly as written.
	Span   Span   // Location of the token in the original query.
}
