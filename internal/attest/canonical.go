package attest

// Unrent canonical JSON: RFC 8785 (JCS) restricted to integers, the bytes an attestation's signature covers. The
// control plane signs in JavaScript (packages/schemas/src/canonical.mjs) and the agent in Go (agent/internal/canonical,
// an internal package of another module, hence this copy); all of them produce the bytes of the shared vectors
// packages/schemas/vectors/canonical.json, which canonical_test.go reads.
//
//   - objects: keys sorted by UTF-16 code units, no whitespace
//   - strings: escaped exactly as ECMAScript JSON.stringify does
//   - numbers: integers within ±(2^53−1) only; anything else is an error

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxSafeInteger = 1<<53 - 1

var errNotCanonical = errors.New("attest: value cannot be canonicalized")

// canonical returns the canonical bytes of v: a tree of map[string]any, []any, string, bool, nil, json.Number and int64.
func canonical(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := write(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func write(b *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		if !utf8.ValidString(t) {
			return fmt.Errorf("%w: invalid UTF-8", errNotCanonical)
		}
		writeString(b, t)
	case json.Number:
		n, err := intOf(t)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%d", n)
	case int64:
		if t > maxSafeInteger || t < -maxSafeInteger {
			return fmt.Errorf("%w: integer out of safe range", errNotCanonical)
		}
		fmt.Fprintf(b, "%d", t)
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := write(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			if !utf8.ValidString(k) {
				return fmt.Errorf("%w: invalid UTF-8 key", errNotCanonical)
			}
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, k)
			b.WriteByte(':')
			if err := write(b, t[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return fmt.Errorf("%w: unsupported type %T", errNotCanonical, v)
	}
	return nil
}

// intOf accepts only plain integer literals (no fraction, no exponent, no negative zero) in the safe range.
func intOf(n json.Number) (int64, error) {
	s := string(n)
	if strings.ContainsAny(s, ".eE") || s == "-0" {
		return 0, fmt.Errorf("%w: not an integer: %s", errNotCanonical, s)
	}
	z, ok := new(big.Int).SetString(s, 10)
	if !ok || z.Cmp(big.NewInt(maxSafeInteger)) > 0 || z.Cmp(big.NewInt(-maxSafeInteger)) < 0 {
		return 0, fmt.Errorf("%w: integer out of safe range: %s", errNotCanonical, s)
	}
	return z.Int64(), nil
}

// writeString escapes like ECMAScript JSON.stringify: only ", \ and code points below U+0020; \b \t \n \f \r in their
// short forms, the others as \u00xx in lower case. Everything else ('/', '<', '&', non-ASCII, U+2028) is written raw.
func writeString(b *bytes.Buffer, s string) {
	const hex = "0123456789abcdef"
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\r':
			b.WriteString(`\r`)
		case c < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}

// lessUTF16 orders strings by their UTF-16 code units, as JavaScript's default sort does.
func lessUTF16(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}
