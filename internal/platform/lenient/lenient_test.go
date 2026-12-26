package lenient

import (
	"encoding/json"
	"math"
	"testing"
)

func TestNumbers(t *testing.T) {
	type list struct {
		Items []struct {
			N *Int   `json:"n"`
			F *Float `json:"f"`
		} `json:"items"`
	}
	read := func(item string) (list, error) {
		var l list
		err := json.Unmarshal([]byte(`{"items":[`+item+`]}`), &l)
		return l, err
	}
	for _, item := range []string{`{"n":2,"f":-12.5}`, `{"n":"2","f":"-12.5"}`} {
		if l, err := read(item); err != nil || *l.Items[0].N != 2 || *l.Items[0].F != -12.5 {
			t.Errorf("%s: %+v, %v", item, l, err)
		}
	}
	if l, err := read(`{"n":null,"f":null}`); err != nil || l.Items[0].N != nil || l.Items[0].F != nil {
		t.Errorf("null: %+v, %v", l, err)
	}
	for _, item := range []string{
		`"n":"two"`, `"n":""`, `"n":" 2"`, `"n":"null"`, `"n":"1.5"`, `"n":1.5`, `"n":true`, `"n":"2,3"`, `"n":"99999999999999999999"`, `"n":{}`,
	} {
		if l, err := read(`{` + item + `}`); err != nil || *l.Items[0].N != math.MinInt {
			t.Errorf("%s: %+v, %v", item, l, err)
		}
	}
	for _, item := range []string{`"f":"NaN"`, `"f":"Inf"`, `"f":"0x10"`, `"f":"1e999"`, `"f":"12.9 N"`, `"f":[]`, `"f":false`} {
		if l, err := read(`{` + item + `}`); err != nil || !math.IsNaN(float64(*l.Items[0].F)) {
			t.Errorf("%s: %+v, %v", item, l, err)
		}
	}
}

func TestID(t *testing.T) {
	for raw, want := range map[string]string{`"evt_1"`: "evt_1", `42`: "42", `""`: "", `null`: "", ``: ""} {
		if got, ok := ID(json.RawMessage(raw)); !ok || got != want {
			t.Errorf("%s: got %q, %t, want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{`{}`, `["a"]`, `true`} {
		if got, ok := ID(json.RawMessage(raw)); ok || got != "" {
			t.Errorf("%s: got %q, %t, want a refusal", raw, got, ok)
		}
	}
}

func TestText(t *testing.T) {
	for raw, want := range map[string]string{`"280"`: "280", `280`: "280", `"a\"b"`: `a"b`, `null`: "null", ``: "", `{}`: "{}"} {
		if got := Text(json.RawMessage(raw)); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}
