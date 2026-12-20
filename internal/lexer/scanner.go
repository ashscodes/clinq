package lexer

import (
	"fmt"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/token"
)

type scanner struct {
	pos    token.Position
	source string
}

func (s *scanner) advance() (rune, error) {
	r, width, err := s.peek()
	if err != nil {
		return 0, err
	}

	if width == 0 {
		return 0, fmt.Errorf("cannot advance past end of input")
	}

	s.pos.Offset += width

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

func (s *scanner) hasDigitAfterDot() bool {
	dotOffset := s.pos.Offset
	return dotOffset+1 < len(s.source) && isDigit(rune(s.source[dotOffset+1]))
}

func (s *scanner) peek() (rune, int, error) {
	if s.pos.Offset >= len(s.source) {
		return 0, 0, nil
	}

	r, width := utf8.DecodeRuneInString(s.source[s.pos.Offset:])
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

		code = code*16 + digit
		_, err = s.advance()
		if err != nil {
			return 0, err
		}
	}
	return code, nil
}

func (s *scanner) scanNumber() error {
	first, _, err := s.peek()
	if err != nil {
		return err
	}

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

func (s *scanner) scanUnicodeEscape(start token.Position) error {
	code, err := s.scanHexCodeUnit(start)
	if err != nil {
		return err
	}

	if code >= 0xDC00 && code <= 0xDFFF {
		return &Error{
			Message: "unexpected low surrogate",
			Span: token.Span{
				Start: start,
				End:   s.pos,
			},
		}
	}

	if code < 0xD800 || code > 0xDBFF {
		return nil
	}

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

func (s *scanner) skipWhitespace() error {
	return s.scanWhile(func(r rune) bool {
		return r == ' ' ||
			r == '\t' ||
			r == '\n' ||
			r == '\r'
	})
}

func unexpectedOperatorError(r rune, start, end token.Position) error {
	return &Error{
		Message: fmt.Sprintf("unexpected character %q", r),
		Span:    token.Span{Start: start, End: end},
	}
}
