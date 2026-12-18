package money

import (
	"errors"
	"math/big"
	"strconv"
	"strings"
)

// MaxRateDecimals is enough for the smallest units in use.
const MaxRateDecimals = 12

var ErrRate = errors.New("a rate is a positive decimal number with up to 12 decimals between two currencies")

// Rate says how much of the quote currency one unit of the base currency is
// worth, for example 1 EUR = 0.95 CHF. It is an exact decimal number.
type Rate struct {
	base, quote string
	units       int64 // positive
	scale       int
}

// ParseRate reads a number such as "0.9512".
func ParseRate(text, base, quote string) (Rate, error) {
	whole, fraction, point := strings.Cut(text, ".")
	if !digits(whole) || point && !digits(fraction) || len(fraction) > MaxRateDecimals {
		return Rate{}, ErrRate
	}
	units, err := strconv.ParseInt(whole+fraction, 10, 64)
	if err != nil {
		return Rate{}, ErrRate
	}
	return RestoreRate(units, len(fraction), base, quote)
}

// RestoreRate returns a stored rate.
func RestoreRate(units int64, scale int, base, quote string) (Rate, error) {
	if !Supported(base) || !Supported(quote) {
		return Rate{}, ErrCurrency
	}
	if base == quote || units <= 0 || scale < 0 || scale > MaxRateDecimals {
		return Rate{}, ErrRate
	}
	return Rate{base, quote, units, scale}, nil
}

func (r Rate) Base() string  { return r.base }
func (r Rate) Quote() string { return r.quote }
func (r Rate) Units() int64  { return r.units }
func (r Rate) Scale() int    { return r.scale }

// Decimal returns the number as it was entered.
func (r Rate) Decimal() string { return Amount{minor: r.units, scale: r.scale}.Decimal() }

// Convert returns the amount in the other currency of the rate, rounded to its
// smallest unit, halves away from zero. This is the only place that rounds.
func (r Rate) Convert(a Amount) (Amount, error) {
	var to string
	above, below := big.NewInt(r.units), power(r.scale)
	switch a.currency {
	case "":
		return Amount{}, ErrMismatch
	case r.base:
		to = r.quote
	case r.quote:
		to, above, below = r.base, below, above
	default:
		return Amount{}, ErrMismatch
	}
	scale := scales[to]
	above.Mul(above, power(scale)).Mul(above, new(big.Int).Abs(big.NewInt(a.minor)))
	below.Mul(below, power(a.scale))
	// floor(x + 1/2) = floor((2*above + below) / (2*below))
	above.Lsh(above, 1).Add(above, below)
	minor := above.Quo(above, below.Lsh(below, 1))
	if !minor.IsInt64() {
		return Amount{}, ErrOverflow
	}
	out := Amount{minor.Int64(), to, scale}
	if a.minor < 0 {
		out = out.Neg()
	}
	return out, nil
}

func power(n int) *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil) }
