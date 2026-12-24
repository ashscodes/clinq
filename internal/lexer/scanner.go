package lexer

import (
	"fmt"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/token"
)

// scanner reads a query one character at a time and keeps track of the current
// position.
//
// It can inspect the next character without moving forward or advance past it
// once it has been processed.
type scanner struct {
	pos    token.Position // Position of the next character to read.
	source string         // Original query text.
}

// advance reads the next rune and moves the scanner forward.
//
// The byte offset increases by the number of bytes used to encode the rune. The
// column increases by one for each rune, regardless of its size in bytes.
//
// CR, LF and CRLF are each treated as a single line break. After a line break,
// the column returns to one.
func (s *scanner) advance() (rune, error) {
	r, width, err := s.peek()
	if err != nil {
		return 0, err
	}

	if width == 0 {
		return 0, fmt.Errorf("cannot advance past end of input")
	}

	s.pos.Offset += width

	// Windows line endings contain two characters (\r\n), but they represent a
	// single line break.
	if r == '\r' {
		if s.pos.Offset < len(s.source) && s.source[s.pos.Offset] == '\n' {
			s.pos.Offset++
		}
		s.pos.Line++
		s.pos.Column = 1
		return r, nil
	}

	if r == '\n' {
		s.pos.Line++
		s.pos.Column = 1
		return r, nil
	}

	s.pos.Column++
	return r, nil
}

// hasDigitAfterDot reports whether the current dot is followed by a digit.
//
// This allows the scanner to distinguish the decimal point in  1.5 from a dot
// that should be returned as a separate token.
func (s *scanner) hasDigitAfterDot() bool {
	dotOffset := s.pos.Offset
	return dotOffset+1 < len(s.source) && isDigit(rune(s.source[dotOffset+1]))
}

// peek returns the next rune and the number of bytes it occupies without moving
// the scanner forward.
//
// This allows the scanner to decide how to handle a character before reading
// past it.
//
// At the end of the query, peek returns a width of zero and no error. Invalid
// UTF-8 produces an [Error].
func (s *scanner) peek() (rune, int, error) {
	if s.pos.Offset >= len(s.source) {
		return 0, 0, nil
	}

	r, width := utf8.DecodeRuneInString(s.source[s.pos.Offset:])

	// RuneError can also appear as a valid character in the query. A width of
	// one distinguishes an invalid byte from a correctly encoded replacement
	// character.
	if r == utf8.RuneError && width == 1 {
		end := s.pos
		end.Offset++
		end.Column++

		return 0, 0, &Error{
			Message: "invalid UTF-8",
			Span: token.Span{
				Start: s.pos,
				End:   end,
			},
		}
	}
	return r, width, nil
}

// scanEscape reads and validates an escape sequence inside a quoted string.
//
// Supported sequences include escaped quotation marks, backslashes, newlines
// and Unicode characters.
//
// The scanner must be positioned at the opening backslash.
func (s *scanner) scanEscape() error {
	start := s.pos

	_, err := s.advance()
	if err != nil {
		return err
	}

	r, width, err := s.peek()
	if err != nil {
		return err
	}

	if width == 0 {
		return &Error{
			Message: "unfinished escape sequence",
			Span: token.Span{
				Start: start,
				End:   s.pos,
			},
		}
	}

	switch r {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		_, err := s.advance()
		if err != nil {
			return err
		}
		return nil

	case 'u':
		return s.scanUnicodeEscape(start)

	default:
		_, err := s.advance()
		if err != nil {
			return err
		}

		return &Error{
			Message: "invalid or unsupported escape sequence",
			Span: token.Span{
				Start: start,
				End:   s.pos,
			},
		}
	}
}

// scanHexCodeUnit reads the letter u and the four hexadecimal digits that
// follow it in a Unicode escape.
//
// For example, \u0041 represents the letter A and has the numeric value 65.
//
// The returned value is a single UTF-16 code unit. Some characters require two
// of these units.
func (s *scanner) scanHexCodeUnit(start token.Position) (uint16, error) {
	_, err := s.advance()
	if err != nil {
		return 0, err
	}

	var code uint16
	for range 4 {
		r, width, err := s.peek()
		if err != nil {
			return 0, err
		}

		digit, ok := hexDigitValue(r)
		if width == 0 || !ok {
			return 0, &Error{
				Message: "unicode escape requires four hex digits",
				Span: token.Span{
					Start: start,
					End:   s.pos,
				},
			}
		}

		// Each hexadecimal digit adds another base-16 position. For example,
		// reading 41 produces (4 * 16) + 1, which is 65.
		code = code*16 + digit
		_, err = s.advance()
		if err != nil {
			return 0, err
		}
	}
	return code, nil
}

// scanNumber reads a number, including an optional fractional part and
// exponent.
//
// Supported forms include 42, 3.14, 1e6 and 1.5e-2.
//
// A leading minus sign is returned as a separate operator so that the parser
// can distinguish negation from subtraction.
//
// A dot belongs to the number only when followed by a digit.
func (s *scanner) scanNumber() error {
	first, _, err := s.peek()
	if err != nil {
		return err
	}

	// Zero can appear on its own or before a decimal point or exponent. Leading
	// zeros in numbers such as 012 are invalid.
	if first == '0' {
		_, err := s.advance()
		if err != nil {
			return err
		}

		next, width, err := s.peek()
		if err != nil {
			return err
		}

		if width > 0 && isDigit(next) {
			start := s.pos
			_, err := s.advance()
			if err != nil {
				return err
			}

			return &Error{
				Message: "leading zero in number",
				Span:    token.Span{Start: start, End: s.pos},
			}
		}
	} else {
		err := s.scanWhile(isDigit)
		if err != nil {
			return err
		}
	}

	r, _, err := s.peek()
	if err != nil {
		return err
	}

	// Read the fractional part when the decimal point is followed by at least
	// one digit.
	if r == '.' && s.hasDigitAfterDot() {
		_, err := s.advance()
		if err != nil {
			return err
		}

		err = s.scanWhile(isDigit)
		if err != nil {
			return err
		}
	}

	r, _, err = s.peek()
	if err != nil {
		return err
	}

	// An exponent may include a sign but must contain at least one digit. For
	// example, 1e-3 is valid, while 1e- is incomplete.
	if r == 'e' || r == 'E' {
		exponentStart := s.pos
		_, err := s.advance()
		if err != nil {
			return err
		}

		r, _, err = s.peek()
		if err != nil {
			return err
		}

		if r == '+' || r == '-' {
			_, err := s.advance()
			if err != nil {
				return err
			}
		}

		r, width, err := s.peek()
		if err != nil {
			return err
		}

		if width == 0 || !isDigit(r) {
			return &Error{
				Message: "exponent requires a digit",
				Span: token.Span{
					Start: exponentStart,
					End:   s.pos,
				},
			}
		}

		err = s.scanWhile(isDigit)
		if err != nil {
			return err
		}
	}

	r, width, err := s.peek()
	if err != nil {
		return err
	}

	// Reject values such as 123abc rather than treating them as a number
	// immediately followed by an identifier.
	if width > 0 && isIdentifierStart(r) {
		start := s.pos
		_, err := s.advance()
		if err != nil {
			return err
		}

		return &Error{
			Message: "invalid character after number",
			Span: token.Span{
				Start: start,
				End:   s.pos,
			},
		}
	}
	return nil
}

// scanOperator reads an operator and returns its [token.Kind].
//
// Some operators share the same first character. For example,  > and >= are
// distinguished by inspecting the next character.
//
// Operators such as && and || require both characters. A single & or | produces
// an error.
func (s *scanner) scanOperator(start token.Position, first rune) (token.Kind, error) {
	_, err := s.advance()
	if err != nil {
		return 0, err
	}

	next, width, err := s.peek()
	if err != nil {
		return 0, err
	}

	switch first {
	case '+':
		return token.Plus, nil

	case '-':
		return token.Minus, nil

	case '*':
		return token.Star, nil

	case '/':
		return token.Slash, nil

	case '%':
		return token.Percent, nil

	case '!':
		if width > 0 && next == '=' {
			_, err := s.advance()
			if err != nil {
				return 0, err
			}
			return token.NotEqual, nil
		}
		return token.Not, nil

	case '=':
		if width == 0 || next != '=' {
			return 0, unexpectedOperatorError(first, start, s.pos)
		}

		_, err := s.advance()
		if err != nil {
			return 0, err
		}
		return token.EqualEqual, nil

	case '<', '>':
		if width > 0 && next == '=' {
			_, err := s.advance()
			if err != nil {
				return 0, err
			}

			if first == '<' {
				return token.LessEqual, nil
			}
			return token.GreaterEqual, nil
		}

		if first == '<' {
			return token.Less, nil
		}
		return token.Greater, nil

	case '&':
		if width == 0 || next != '&' {
			return 0, unexpectedOperatorError(first, start, s.pos)
		}

		_, err := s.advance()
		if err != nil {
			return 0, err
		}
		return token.AndAnd, nil

	case '|':
		if width == 0 || next != '|' {
			return 0, unexpectedOperatorError(first, start, s.pos)
		}

		_, err := s.advance()
		if err != nil {
			return 0, err
		}
		return token.OrOr, nil

	default:
		return 0, unexpectedOperatorError(first, start, s.pos)
	}
}

// scanString reads a double-quoted string, including its opening and closing
// quotation marks.
//
// Escape sequences are checked here but kept in their original form. The
// compiler converts them into their corresponding characters when preparing the
// expression.
//
// Unescaped control characters and missing closing quotation marks produce an
// error.
func (s *scanner) scanString() error {
	start := s.pos

	_, err := s.advance()
	if err != nil {
		return err
	}

	for {
		r, width, err := s.peek()
		if err != nil {
			return err
		}

		if width == 0 {
			return &Error{
				Message: "unterminated string",
				Span:    token.Span{Start: start, End: s.pos},
			}
		}

		if r == '\\' {
			err := s.scanEscape()
			if err != nil {
				return err
			}
			continue
		}

		// Control characters must be escaped inside strings. For example, a
		// newline must be written as \n rather than entered directly.
		if r < 0x20 {
			controlStart := s.pos
			_, err := s.advance()
			if err != nil {
				return err
			}

			return &Error{
				Message: "invalid control character in string",
				Span: token.Span{
					Start: controlStart,
					End:   s.pos,
				},
			}
		}

		_, err = s.advance()
		if err != nil {
			return err
		}

		if r == '"' {
			return nil
		}
	}
}

// scanUnicodeEscape checks that a Unicode escape represents a valid character.
//
// Many characters can be written using a single escape, such as \u0041 for A.
//
// Other characters require two escapes. For example, the smiling face 😀 can be
// written as \uD83D\uDE00.
//
// These two values form a UTF-16 surrogate pair. The first is called the high
// surrogate and the second is called the low surrogate. Neither is valid on its
// own.
func (s *scanner) scanUnicodeEscape(start token.Position) error {
	code, err := s.scanHexCodeUnit(start)
	if err != nil {
		return err
	}

	// A low surrogate cannot appear without a preceding high surrogate.
	if code >= 0xDC00 && code <= 0xDFFF {
		return &Error{
			Message: "unexpected low surrogate",
			Span: token.Span{
				Start: start,
				End:   s.pos,
			},
		}
	}

	// Only a high surrogate requires a second Unicode escape.
	if code < 0xD800 || code > 0xDBFF {
		return nil
	}

	// Remember where the first escape ends so that an incomplete pair can be
	// reported at the correct position.
	highEnd := s.pos

	r, width, err := s.peek()
	if err != nil {
		return err
	}

	if width == 0 || r != '\\' {
		return &Error{
			Message: "unpaired high surrogate",
			Span: token.Span{
				Start: start,
				End:   highEnd,
			},
		}
	}

	_, err = s.advance()
	if err != nil {
		return err
	}

	r, width, err = s.peek()
	if err != nil {
		return err
	}

	if width == 0 || r != 'u' {
		return &Error{
			Message: "unpaired high surrogate",
			Span: token.Span{
				Start: start,
				End:   highEnd,
			},
		}
	}

	low, err := s.scanHexCodeUnit(highEnd)
	if err != nil {
		return err
	}

	if low < 0xDC00 || low > 0xDFFF {
		return &Error{
			Message: "expected low surrogate",
			Span: token.Span{
				Start: start,
				End:   highEnd,
			},
		}
	}
	return nil
}

// scanWhile reads consecutive characters while match returns true.
//
// The first character that does not match is left for the next operation to
// process. Reading also stops at the end of the query.
func (s *scanner) scanWhile(match func(rune) bool) error {
	for {
		r, width, err := s.peek()
		if err != nil {
			return err
		}

		if width == 0 || !match(r) {
			return nil
		}

		_, err = s.advance()
		if err != nil {
			return err
		}
	}
}

// skipWhitespace consumes spaces, tabs and line breaks.
func (s *scanner) skipWhitespace() error {
	return s.scanWhile(func(r rune) bool {
		return r == ' ' ||
			r == '\t' ||
			r == '\n' ||
			r == '\r'
	})
}

// unexpectedOperatorError reports an invalid operator at the given position in
// the query.
func unexpectedOperatorError(r rune, start, end token.Position) error {
	return &Error{
		Message: fmt.Sprintf("unexpected character %q", r),
		Span: token.Span{
			Start: start,
			End:   end,
		},
	}
}
