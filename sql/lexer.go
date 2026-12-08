// Package sql runs a MySQL-flavoured subset of SQL on DuoDB collections.
//
// A SQL table is a collection: each row is a document and each column a
// field. CREATE TABLE stores the column list, types, keys and the
// auto-increment counter in the collection's metadata, so documents written
// through SQL stay readable through the document API and the other way round.
// Collections that never had CREATE TABLE can still be queried: their columns
// are the fields found in the documents.
package sql

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokKind int

const (
	tEOF tokKind = iota
	tIdent
	tQuoted // `backtick` identifier
	tNumber
	tString
	tParam // ?
	tOp
	tVar // @name or @@name
)

type token struct {
	kind tokKind
	text string // identifier text as written, op text, string contents
	pos  int
}

func (t token) is(word string) bool {
	return t.kind == tIdent && strings.EqualFold(t.text, word)
}

type lexer struct {
	src  string
	pos  int
	toks []token
}

// SyntaxError is a parse error with the position it happened at.
type SyntaxError struct {
	Msg  string
	Near string
}

func (e *SyntaxError) Error() string {
	if e.Near == "" {
		return "You have an error in your SQL syntax: " + e.Msg + " at the end of the query"
	}
	return fmt.Sprintf("You have an error in your SQL syntax: %s near '%s'", e.Msg, e.Near)
}

func lex(src string) ([]token, error) {
	l := &lexer{src: src}
	for {
		l.skipSpace()
		if l.pos >= len(l.src) {
			l.toks = append(l.toks, token{kind: tEOF, pos: l.pos})
			return l.toks, nil
		}
		start := l.pos
		c := l.src[l.pos]
		switch {
		case c == '\'' || c == '"':
			s, err := l.readString(c)
			if err != nil {
				return nil, err
			}
			l.toks = append(l.toks, token{kind: tString, text: s, pos: start})
		case c == '`':
			end := strings.IndexByte(l.src[l.pos+1:], '`')
			if end < 0 {
				return nil, &SyntaxError{Msg: "unclosed `", Near: near(l.src, start)}
			}
			l.toks = append(l.toks, token{kind: tQuoted, text: l.src[l.pos+1 : l.pos+1+end], pos: start})
			l.pos += end + 2
		case c >= '0' && c <= '9' || (c == '.' && l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1])):
			l.toks = append(l.toks, token{kind: tNumber, text: l.readNumber(), pos: start})
		case c == '?':
			l.pos++
			l.toks = append(l.toks, token{kind: tParam, text: "?", pos: start})
		case c == '@':
			l.pos++
			if l.pos < len(l.src) && l.src[l.pos] == '@' {
				l.pos++
			}
			name := l.readWord()
			if l.pos < len(l.src) && l.src[l.pos] == '.' { // @@session.x
				l.pos++
				name = l.readWord()
			}
			if name == "" && l.pos < len(l.src) && l.src[l.pos] == '`' {
				end := strings.IndexByte(l.src[l.pos+1:], '`')
				if end >= 0 {
					name = l.src[l.pos+1 : l.pos+1+end]
					l.pos += end + 2
				}
			}
			l.toks = append(l.toks, token{kind: tVar, text: strings.ToLower(name), pos: start})
		case isWordStart(c):
			// X'ABCD' hex string, b'0101' bit string
			if (c == 'x' || c == 'X' || c == 'b' || c == 'B') && l.pos+1 < len(l.src) && l.src[l.pos+1] == '\'' {
				l.pos++
				s, err := l.readString('\'')
				if err != nil {
					return nil, err
				}
				v, err := decodeHexOrBits(c, s)
				if err != nil {
					return nil, &SyntaxError{Msg: err.Error(), Near: near(l.src, start)}
				}
				l.toks = append(l.toks, token{kind: tString, text: v, pos: start})
				continue
			}
			w := l.readWord()
			// charset introducers: _binary'...', _utf8mb4'...' are plain strings
			if len(w) > 1 && w[0] == '_' && l.pos < len(l.src) && (l.src[l.pos] == '\'' || l.src[l.pos] == '"') {
				switch strings.ToLower(w) {
				case "_binary", "_utf8mb4", "_utf8mb3", "_utf8", "_latin1", "_ascii":
					continue
				}
			}
			l.toks = append(l.toks, token{kind: tIdent, text: w, pos: start})
		default:
			op := l.readOp()
			if op == "" {
				return nil, &SyntaxError{Msg: fmt.Sprintf("unexpected character %q", c), Near: near(l.src, start)}
			}
			l.toks = append(l.toks, token{kind: tOp, text: op, pos: start})
		}
	}
}

func near(src string, pos int) string {
	s := src[pos:]
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isWordStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func (l *lexer) skipSpace() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			l.pos++
		case c == '#' || (c == '-' && strings.HasPrefix(l.src[l.pos:], "-- ")) || strings.HasPrefix(l.src[l.pos:], "--\n") || l.src[l.pos:] == "--":
			end := strings.IndexByte(l.src[l.pos:], '\n')
			if end < 0 {
				l.pos = len(l.src)
			} else {
				l.pos += end + 1
			}
		case c == '/' && strings.HasPrefix(l.src[l.pos:], "/*"):
			// /*! ... */ version comments hold real SQL in MySQL dumps: keep their body.
			if strings.HasPrefix(l.src[l.pos:], "/*!") {
				l.pos += 3
				for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
					l.pos++
				}
				end := strings.Index(l.src[l.pos:], "*/")
				if end >= 0 {
					l.src = l.src[:l.pos+end] + "  " + l.src[l.pos+end+2:]
				}
				continue
			}
			end := strings.Index(l.src[l.pos+2:], "*/")
			if end < 0 {
				l.pos = len(l.src)
			} else {
				l.pos += end + 4
			}
		default:
			return
		}
	}
}

func (l *lexer) readWord() string {
	start := l.pos
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if isWordStart(c) || isDigit(c) {
			if c >= 0x80 {
				r, n := utf8.DecodeRuneInString(l.src[l.pos:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break
				}
				l.pos += n
				continue
			}
			l.pos++
			continue
		}
		break
	}
	return l.src[start:l.pos]
}

func (l *lexer) readNumber() string {
	start := l.pos
	if strings.HasPrefix(l.src[l.pos:], "0x") || strings.HasPrefix(l.src[l.pos:], "0X") {
		l.pos += 2
		for l.pos < len(l.src) && strings.IndexByte("0123456789abcdefABCDEF", l.src[l.pos]) >= 0 {
			l.pos++
		}
		return l.src[start:l.pos]
	}
	for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
		l.pos++
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' {
		l.pos++
		for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
			l.pos++
		}
	}
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		p := l.pos + 1
		if p < len(l.src) && (l.src[p] == '+' || l.src[p] == '-') {
			p++
		}
		if p < len(l.src) && isDigit(l.src[p]) {
			l.pos = p
			for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
				l.pos++
			}
		}
	}
	return l.src[start:l.pos]
}

func (l *lexer) readString(q byte) (string, error) {
	start := l.pos
	l.pos++
	var b strings.Builder
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' && l.pos+1 < len(l.src) {
			l.pos++
			switch e := l.src[l.pos]; e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '0':
				b.WriteByte(0)
			case 'b':
				b.WriteByte('\b')
			case 'Z':
				b.WriteByte(26)
			case '%', '_':
				b.WriteByte('\\') // kept for LIKE
				b.WriteByte(e)
			default:
				b.WriteByte(e)
			}
			l.pos++
			continue
		}
		if c == q {
			if l.pos+1 < len(l.src) && l.src[l.pos+1] == q {
				b.WriteByte(q)
				l.pos += 2
				continue
			}
			l.pos++
			return b.String(), nil
		}
		b.WriteByte(c)
		l.pos++
	}
	return "", &SyntaxError{Msg: "unclosed string", Near: near(l.src, start)}
}

var ops = []string{"<=>", "->>", "<>", "!=", "<=", ">=", ":=", "||", "&&", "->", "<<", ">>",
	"=", "<", ">", "+", "-", "*", "/", "%", "(", ")", ",", ".", ";", "!", "~", "&", "|", "^"}

func (l *lexer) readOp() string {
	for _, o := range ops {
		if strings.HasPrefix(l.src[l.pos:], o) {
			l.pos += len(o)
			return o
		}
	}
	return ""
}

func decodeHexOrBits(kind byte, s string) (string, error) {
	if kind == 'x' || kind == 'X' {
		if len(s)%2 == 1 {
			s = "0" + s
		}
		out := make([]byte, len(s)/2)
		for i := range out {
			var v byte
			for _, c := range []byte(s[2*i : 2*i+2]) {
				v <<= 4
				switch {
				case c >= '0' && c <= '9':
					v |= c - '0'
				case c >= 'a' && c <= 'f':
					v |= c - 'a' + 10
				case c >= 'A' && c <= 'F':
					v |= c - 'A' + 10
				default:
					return "", fmt.Errorf("bad hex string")
				}
			}
			out[i] = v
		}
		return string(out), nil
	}
	var n uint64
	for _, c := range s {
		if c != '0' && c != '1' {
			return "", fmt.Errorf("bad bit string")
		}
		n = n<<1 | uint64(c-'0')
	}
	var out []byte
	for n > 0 {
		out = append([]byte{byte(n)}, out...)
		n >>= 8
	}
	if len(out) == 0 {
		out = []byte{0}
	}
	return string(out), nil
}
