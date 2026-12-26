// Package lenient reads values that clients write in more than one way: a number may
// also come as text, "2" for 2.
package lenient

import (
	"encoding/json"
	"math"
)

// Int is a whole number. Anything else in its place becomes math.MinInt, and not an
// error, because the decoder would lose the name of the field. So check the range,
// and name the field there.
type Int int

// UnmarshalJSON implements json.Unmarshaler.
func (n *Int) UnmarshalJSON(b []byte) error {
	if string(b) != "null" && !number(b, (*int)(n)) {
		*n = math.MinInt
	}
	return nil
}

// Float is a number. Anything else in its place becomes NaN, for the same reason: no
// range contains it.
type Float float64

// UnmarshalJSON implements json.Unmarshaler.
func (f *Float) UnmarshalJSON(b []byte) error {
	if string(b) != "null" && !number(b, (*float64)(f)) {
		*f = Float(math.NaN())
	}
	return nil
}

func number[T int | float64](b []byte, to *T) bool {
	text := Text(b)
	// Without the first check the text "null" would be a number.
	return text != "" && (text[0] == '-' || '0' <= text[0] && text[0] <= '9') && json.Unmarshal([]byte(text), to) == nil
}

// ID reads an id, which is text. A client with ids of its own may send numbers, which
// stand for their digits. It is "" when there is none, and not ok for anything else.
func ID(raw json.RawMessage) (id string, ok bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", true
	}
	if raw[0] == '"' || raw[0] == '-' || '0' <= raw[0] && raw[0] <= '9' {
		return Text(raw), true
	}
	return "", false
}

// Text returns what is inside the quotes of a JSON string, and any other value as it
// is written. So an id or an amount reads the same with quotes and without.
func Text(raw json.RawMessage) string {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}
