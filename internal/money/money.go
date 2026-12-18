// Package money calculates with exact amounts. It never uses floating point,
// never rounds, and reports an error instead of overflowing or mixing
// currencies. Converting between currencies needs its own ADR (M1).
package money

import (
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
)

var (
	ErrCurrency  = errors.New("the currency is not supported")
	ErrMismatch  = errors.New("the amounts have different currencies or scales")
	ErrOverflow  = errors.New("the amount is too large")
	ErrFormat    = errors.New("not a decimal number such as -12.50")
	ErrPrecision = errors.New("more decimals than the currency has")
	ErrWeights   = errors.New("the weights must not be negative and need a positive sum")
)

// Amount is an exact quantity of one currency. The zero value has no currency
// and cannot be combined with other amounts.
type Amount struct {
	minor    int64 // never math.MinInt64, so every amount can be negated
	currency string
	scale    int
}

// New returns an amount of minor units, for example 1250 for CHF 12.50.
func New(minor int64, currency string) (Amount, error) {
	scale, ok := scales[currency]
	if !ok {
		return Amount{}, ErrCurrency
	}
	return Restore(minor, currency, scale)
}

// Restore returns a stored amount. It keeps the stored scale, even if the
// currency has another one today.
func Restore(minor int64, currency string, scale int) (Amount, error) {
	if !Supported(currency) || scale < 0 || scale > 18 {
		return Amount{}, ErrCurrency
	}
	if minor == math.MinInt64 {
		return Amount{}, ErrOverflow
	}
	return Amount{minor, currency, scale}, nil
}

// Parse reads digits with an optional minus sign and decimal point. Importers
// must convert local formats first, because "1,234" is ambiguous.
func Parse(text, currency string) (Amount, error) {
	scale, ok := scales[currency]
	if !ok {
		return Amount{}, ErrCurrency
	}
	unsigned, negative := strings.CutPrefix(text, "-")
	whole, fraction, point := strings.Cut(unsigned, ".")
	if !digits(whole) || point && !digits(fraction) {
		return Amount{}, ErrFormat
	}
	if len(fraction) > scale {
		return Amount{}, ErrPrecision
	}
	minor, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", scale-len(fraction)), 10, 64)
	if err != nil { // only the range is left to fail
		return Amount{}, ErrOverflow
	}
	if negative {
		minor = -minor
	}
	return Amount{minor, currency, scale}, nil
}

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func (a Amount) Minor() int64     { return a.minor }
func (a Amount) Currency() string { return a.currency }
func (a Amount) Scale() int       { return a.scale }
func (a Amount) Sign() int        { return big.NewInt(a.minor).Sign() }

// Decimal returns the amount in the format of Parse, without the currency.
func (a Amount) Decimal() string {
	text, sign := strconv.FormatInt(a.minor, 10), ""
	if a.minor < 0 {
		text, sign = text[1:], "-"
	}
	if a.scale == 0 {
		return sign + text
	}
	if missing := a.scale + 1 - len(text); missing > 0 {
		text = strings.Repeat("0", missing) + text
	}
	point := len(text) - a.scale
	return sign + text[:point] + "." + text[point:]
}

// String is for diagnostics; the interface formats amounts by locale.
func (a Amount) String() string { return a.currency + " " + a.Decimal() }

func (a Amount) compatible(b Amount) error {
	if a.currency == "" || a.currency != b.currency || a.scale != b.scale {
		return ErrMismatch
	}
	return nil
}

func (a Amount) Neg() Amount {
	a.minor = -a.minor
	return a
}

func (a Amount) Add(b Amount) (Amount, error) {
	if err := a.compatible(b); err != nil {
		return Amount{}, err
	}
	if b.minor > 0 && a.minor > math.MaxInt64-b.minor || b.minor < 0 && a.minor < -math.MaxInt64-b.minor {
		return Amount{}, ErrOverflow
	}
	a.minor += b.minor
	return a, nil
}

func (a Amount) Sub(b Amount) (Amount, error) { return a.Add(b.Neg()) }

// Compare returns -1, 0 or 1.
func (a Amount) Compare(b Amount) (int, error) {
	if err := a.compatible(b); err != nil {
		return 0, err
	}
	return big.NewInt(a.minor).Cmp(big.NewInt(b.minor)), nil
}

// Allocate splits the amount in proportion to the weights. The parts always
// add up to the amount. Units left over go to the largest remainders, and to
// the earlier part if those are equal, so the result is reproducible.
func (a Amount) Allocate(weights []int64) ([]Amount, error) {
	if a.currency == "" {
		return nil, ErrCurrency
	}
	total := new(big.Int)
	for _, w := range weights {
		if w < 0 {
			return nil, ErrWeights
		}
		total.Add(total, big.NewInt(w))
	}
	if total.Sign() == 0 {
		return nil, ErrWeights
	}
	parts := make([]Amount, len(weights))
	remainders := make([]*big.Int, len(weights))
	size := new(big.Int).Abs(big.NewInt(a.minor))
	left := size.Int64()
	for i, w := range weights {
		share, rest := new(big.Int).QuoRem(new(big.Int).Mul(size, big.NewInt(w)), total, new(big.Int))
		parts[i] = Amount{share.Int64(), a.currency, a.scale}
		remainders[i] = rest
		left -= share.Int64()
	}
	// left is smaller than the number of parts with a remainder.
	for ; left > 0; left-- {
		best := 0
		for i, r := range remainders {
			if r.Cmp(remainders[best]) > 0 {
				best = i
			}
		}
		parts[best].minor++
		remainders[best] = new(big.Int)
	}
	if a.minor < 0 {
		for i := range parts {
			parts[i] = parts[i].Neg()
		}
	}
	return parts, nil
}
