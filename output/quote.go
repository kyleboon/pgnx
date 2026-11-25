package output

import "strings"

// appendQuotedTagValue appends v to b in double quotes the way pgn-extract's
// output.c does (fprintf "[%s \"%s\"]"): bytes are written verbatim, with no
// Go-style escaping of non-printable runes such as U+00A0 or tab. pgn-extract's
// lexer keeps source escape sequences intact and the pgn package does the
// same, so existing \" and \\ pairs and lone backslashes pass through
// unchanged; only an unescaped double quote is escaped. A value holding
// neither character, the common case, is copied in one append.
func appendQuotedTagValue(b []byte, v string) []byte {
	b = append(b, '"')
	if strings.IndexByte(v, '"') < 0 && strings.IndexByte(v, '\\') < 0 {
		b = append(b, v...)
		return append(b, '"')
	}
	for i := 0; i < len(v); i++ {
		switch c := v[i]; c {
		case '\\':
			b = append(b, c)
			if i+1 < len(v) {
				i++
				b = append(b, v[i])
			}
		case '"':
			b = append(b, '\\', '"')
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}
