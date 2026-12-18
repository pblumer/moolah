package money

import (
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

func rate(t *testing.T, text, base, quote string) Rate {
	t.Helper()
	r, err := ParseRate(text, base, quote)
	if err != nil {
		t.Fatal(text, err)
	}
	return r
}

func TestParseRate(t *testing.T) {
	for text, want := range map[string]error{
		"0.95": nil, "1": nil, "157.1200": nil, "0.000000000001": nil, "9223372036854775807": nil,
		"": ErrRate, "0": ErrRate, "0.00": ErrRate, "-1": ErrRate, "+1": ErrRate, ".5": ErrRate, "5.": ErrRate, "1,5": ErrRate,
		"1e3": ErrRate, "NaN": ErrRate, "0.0000000000001": ErrRate, "9223372036854775808": ErrRate, " 1": ErrRate,
	} {
		r, err := ParseRate(text, "EUR", "CHF")
		if !errors.Is(err, want) || err == nil && r.Decimal() != text {
			t.Errorf("%q: %v %v", text, r, err)
		}
	}
	for _, pair := range [][2]string{{"EUR", "EUR"}, {"EUR", "XXX"}, {"", "EUR"}} {
		if _, err := ParseRate("1", pair[0], pair[1]); err == nil {
			t.Error(pair)
		}
	}
}

func TestConvert(t *testing.T) {
	for _, c := range []struct{ amount, currency, rate, base, quote, want string }{
		{"100.00", "EUR", "0.95", "EUR", "CHF", "95.00"},
		{"95.00", "CHF", "0.95", "EUR", "CHF", "100.00"}, // the inverse
		{"0.01", "EUR", "0.5", "EUR", "CHF", "0.01"},     // halves away from zero
		{"-0.01", "EUR", "0.5", "EUR", "CHF", "-0.01"},
		{"0.01", "EUR", "0.499999999999", "EUR", "CHF", "0.00"},
		{"0.03", "EUR", "0.5", "EUR", "CHF", "0.02"}, // not to even
		{"1500", "JPY", "0.0058", "JPY", "CHF", "8.70"},
		{"8.70", "CHF", "0.0058", "JPY", "CHF", "1500"},
		{"1.234", "KWD", "2.6", "KWD", "CHF", "3.21"}, // 3.2084
		{"1.00", "CHF", "3", "KWD", "CHF", "0.333"},
	} {
		a, err := Parse(c.amount, c.currency)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := rate(t, c.rate, c.base, c.quote).Convert(a); err != nil || got.Decimal() != c.want || got.Currency() == c.currency {
			t.Errorf("%+v: %v %v", c, got, err)
		}
	}
	// Never over a third currency.
	usd, _ := New(1, "USD")
	if _, err := rate(t, "1", "EUR", "CHF").Convert(usd); !errors.Is(err, ErrMismatch) {
		t.Error(err)
	}
	if _, err := rate(t, "1", "EUR", "CHF").Convert(Amount{}); !errors.Is(err, ErrMismatch) {
		t.Error(err)
	}
}

// TestConvertProperties compares with exact fractions, also near the limits.
func TestConvertProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 10))
	currencies := []string{"CHF", "EUR", "JPY", "KWD"}
	half := big.NewRat(1, 2)
	overflows := 0
	for range 50_000 {
		from, to := currencies[r.IntN(4)], currencies[r.IntN(4)]
		if from == to {
			continue
		}
		units, scale := r.Int64()>>r.IntN(62)+1, r.IntN(MaxRateDecimals+1)
		if units <= 0 {
			units = math.MaxInt64
		}
		a, err := New(r.Int64()>>r.IntN(63), from)
		if err != nil {
			t.Fatal(err)
		}
		factor := new(big.Rat).SetFrac(big.NewInt(units), power(scale))
		rate, err := RestoreRate(units, scale, from, to)
		if r.IntN(2) == 0 {
			rate, err = RestoreRate(units, scale, to, from)
			factor.Inv(factor)
		}
		if err != nil {
			t.Fatal(err)
		}
		exact := new(big.Rat).SetFrac(big.NewInt(a.Minor()), power(a.Scale()))
		exact.Mul(exact, factor).Mul(exact, new(big.Rat).SetInt(power(scales[to])))
		got, err := rate.Convert(a)
		limit := new(big.Rat).SetInt64(math.MaxInt64)
		if errors.Is(err, ErrOverflow) {
			overflows++
			if exact.Add(exact, half).Cmp(limit) <= 0 {
				t.Fatalf("%v at %v: overflow for %v", a, rate, exact)
			}
			continue
		}
		if err != nil || got.Currency() != to || got.Scale() != scales[to] {
			t.Fatal(a, rate, got, err)
		}
		// At most half a unit off; exactly half only away from zero.
		off := new(big.Rat).Sub(new(big.Rat).SetInt64(got.Minor()), exact)
		if c := new(big.Rat).Abs(off).Cmp(half); c > 0 || c == 0 && off.Sign() != exact.Sign() {
			t.Fatalf("%v at %v: %v, exactly %v", a, rate, got, exact)
		}
		if opposite, err := rate.Convert(a.Neg()); err != nil || opposite != got.Neg() {
			t.Fatal("a reversal must cancel out:", a, rate, opposite, err)
		}
	}
	if overflows == 0 {
		t.Error("no case near the limits")
	}
}
