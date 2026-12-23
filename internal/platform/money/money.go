// Package money holds amounts as whole paise, so that no float ever touches them.
package money

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// Money is an amount in paise. In JSON it is a plain number of rupees, and in
// Postgres a numeric(12,2).
type Money int64

// Max is the largest amount that numeric(12,2) can hold.
const Max Money = 999_999_999_999

var errFormat = errors.New("must be a number with at most 2 decimals")

// Parse reads a decimal such as 120, 120.5 or -3.25. It refuses exponents and
// more than 2 decimals.
func Parse(s string) (Money, error) {
	digits, negative := strings.CutPrefix(s, "-")
	whole, fraction, hasPoint := strings.Cut(digits, ".")
	if !allDigits(whole) || (hasPoint && !allDigits(fraction)) || len(fraction) > 2 {
		return 0, errFormat
	}
	paise, err := strconv.ParseInt(whole+(fraction + "00")[:2], 10, 64)
	if err != nil || Money(paise) > Max {
		return 0, errors.New("is too large")
	}
	if negative {
		paise = -paise
	}
	return Money(paise), nil
}

func allDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// String returns the amount in rupees, with 2 decimals only when it has any.
func (m Money) String() string {
	sign, n := "", uint64(m) //nolint:gosec // a negative m is fixed on the next line
	if m < 0 {
		sign, n = "-", -n
	}
	if n%100 == 0 {
		return sign + strconv.FormatUint(n/100, 10)
	}
	return fmt.Sprintf("%s%d.%02d", sign, n/100, n%100)
}

// Times returns m × n, or false when the result is above Max.
func (m Money) Times(n int64) (Money, bool) {
	if m < 0 || n < 0 || (n > 0 && m > Max/Money(n)) {
		return 0, false
	}
	return m * Money(n), true
}

// MarshalJSON writes a plain JSON number.
func (m Money) MarshalJSON() ([]byte, error) { return []byte(m.String()), nil }

// UnmarshalJSON reads a plain JSON number. A quoted one is refused.
func (m *Money) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	v, err := Parse(string(b))
	if err != nil {
		return err
	}
	*m = v
	return nil
}

// NumericValue implements pgtype.NumericValuer.
func (m Money) NumericValue() (pgtype.Numeric, error) {
	return pgtype.Numeric{Int: big.NewInt(int64(m)), Exp: -2, Valid: true}, nil
}

// ScanNumeric implements pgtype.NumericScanner.
func (m *Money) ScanNumeric(n pgtype.Numeric) error {
	if !n.Valid || n.NaN || n.InfinityModifier != pgtype.Finite {
		return errors.New("money: not a finite number")
	}
	// The value is n.Int × 10^n.Exp rupees, which is n.Int × 10^(n.Exp+2) paise.
	v, shift := new(big.Int).Set(n.Int), n.Exp+2
	power := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(max(shift, -shift))), nil)
	if shift >= 0 {
		v.Mul(v, power)
	} else if _, rest := v.QuoRem(v, power, new(big.Int)); rest.Sign() != 0 {
		return errors.New("money: more than 2 decimals")
	}
	if !v.IsInt64() || v.Int64() == math.MinInt64 {
		return errors.New("money: out of range")
	}
	*m = Money(v.Int64())
	return nil
}
