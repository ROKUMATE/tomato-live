package money

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestParse(t *testing.T) {
	good := map[string]Money{
		"0": 0, "120": 12000, "120.5": 12050, "120.50": 12050, "0.01": 1, "-3.25": -325,
		// These are the classic values that floats get wrong.
		"1.15": 115, "4.35": 435, "1001.10": 100110, "9999999999.99": Max,
	}
	for in, want := range good {
		if got, err := Parse(in); err != nil || got != want {
			t.Errorf("Parse(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "-", ".", "1.", ".5", "1.234", "1.200", "1e2", "+1", " 1", "1,000", "abc", "NaN",
		"--1", "0x10", "10000000000", "99999999999999999999",
	} {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %d, want an error", in, got)
		}
	}
}

func TestJSON(t *testing.T) {
	for in, want := range map[Money]string{0: "0", 24000: "240", 24050: "240.50", 5: "0.05", -325: "-3.25"} {
		b, err := json.Marshal(in)
		if err != nil || string(b) != want {
			t.Errorf("Marshal(%d) = %s, %v; want %s", in, b, err, want)
		}
		var back Money
		if err := json.Unmarshal(b, &back); err != nil || back != in {
			t.Errorf("Unmarshal(%s) = %d, %v; want %d", b, back, err, in)
		}
	}
	for _, in := range []string{`"240"`, `240.555`, `2e2`, `true`, `{}`} {
		var m Money
		if err := json.Unmarshal([]byte(in), &m); err == nil {
			t.Errorf("Unmarshal(%s) = %d, want an error", in, m)
		}
	}
}

func TestTimes(t *testing.T) {
	if got, ok := Money(12050).Times(3); !ok || got != 36150 {
		t.Errorf("got %d, %v", got, ok)
	}
	if got, ok := Max.Times(2); ok {
		t.Errorf("overflow returned %d", got)
	}
}

func TestScanNumeric(t *testing.T) {
	tests := []struct {
		digits int64
		exp    int32
		want   Money
		ok     bool
	}{
		{24050, -2, 24050, true}, {24, 1, 24000, true}, {240500, -3, 24050, true}, {240555, -3, 0, false},
	}
	for _, tt := range tests {
		var m Money
		err := m.ScanNumeric(pgtype.Numeric{Int: big.NewInt(tt.digits), Exp: tt.exp, Valid: true})
		if (err == nil) != tt.ok || m != tt.want {
			t.Errorf("%de%d: got %d, %v", tt.digits, tt.exp, m, err)
		}
	}
	var m Money
	if err := m.ScanNumeric(pgtype.Numeric{}); err == nil {
		t.Error("NULL was accepted")
	}
}
