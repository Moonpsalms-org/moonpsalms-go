package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"unicode/utf16"
)

// ContentHash reproduces pipeline.mjs canonical(row without content_hash).
func ContentHash(line []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	var row map[string]any
	if err := decoder.Decode(&row); err != nil || row == nil {
		return "", fmt.Errorf("%w: expected a JSON object", ErrInvalidRecord)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%w: unexpected trailing JSON", ErrInvalidRecord)
	}
	delete(row, "content_hash")
	var out bytes.Buffer
	if err := canonical(&out, row); err != nil {
		return "", err
	}
	sum := sha256.Sum256(out.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

func canonical(out *bytes.Buffer, value any) error {
	switch value := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		out.WriteString(strconv.FormatBool(value))
	case string:
		writeString(out, value)
	case json.Number:
		number, err := strconv.ParseFloat(string(value), 64)
		if err != nil {
			return fmt.Errorf("%w: number outside JavaScript JSON range", ErrInvalidRecord)
		}
		// encoding/json uses the ECMAScript fixed/exponent thresholds and shortest float representation.
		if number == 0 {
			out.WriteByte('0')
			break
		}
		encoded, err := json.Marshal(number)
		if err != nil {
			return fmt.Errorf("%w: encode JavaScript number: %w", ErrInvalidRecord, err)
		}
		out.Write(encoded)
	case []any:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := canonical(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		keys := slices.Collect(maps.Keys(value))
		// JavaScript Object.keys(...).sort() compares UTF-16 code units, including astral keys.
		slices.SortFunc(keys, func(a, b string) int { return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))) })
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			writeString(out, key)
			out.WriteByte(':')
			if err := canonical(out, value[key]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return fmt.Errorf("%w: unsupported JSON value", ErrInvalidRecord)
	}
	return nil
}

func writeString(out *bytes.Buffer, value string) {
	const digits = "0123456789abcdef"
	out.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 0x20 {
				out.WriteString(`\u00`)
				out.WriteByte(digits[byte(r)>>4])
				out.WriteByte(digits[byte(r)&15])
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
}
