package money

import (
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func must(t *testing.T, minor int64, currency string) Amount {
	t.Helper()
	a, err := New(minor, currency)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		text, currency string
		minor          int64
		err            error
	}{
		{"12.50", "CHF", 1250, nil},
		{"12.5", "CHF", 1250, nil},
		{"-0.05", "EUR", -5, nil},
		{"007", "EUR", 700, nil},
		{"-0", "EUR", 0, nil},
		{"0.1", "USD", 10, nil},
		{"1500", "JPY", 1500, nil},
		{"1.234", "KWD", 1234, nil},
		{"92233720368547758.07", "CHF", math.MaxInt64, nil},
		{"-92233720368547758.07", "CHF", -math.MaxInt64, nil},
		{"92233720368547758.08", "CHF", 0, ErrOverflow},
		{"-92233720368547758.08", "CHF", 0, ErrOverflow},
		{strings.Repeat("9", 1000), "CHF", 0, ErrOverflow},
		{"1.005", "CHF", 0, ErrPrecision},
		{"1.5", "JPY", 0, ErrPrecision},
		{"1", "XXX", 0, ErrCurrency},
		{"1", "chf", 0, ErrCurrency},
		{"", "CHF", 0, ErrFormat},
		{"-", "CHF", 0, ErrFormat},
		{"--1", "CHF", 0, ErrFormat},
		{"+1", "CHF", 0, ErrFormat},
		{".5", "CHF", 0, ErrFormat},
		{"5.", "CHF", 0, ErrFormat},
		{"1,50", "CHF", 0, ErrFormat},
		{"1'000", "CHF", 0, ErrFormat},
		{"1_000", "CHF", 0, ErrFormat},
		{"1e3", "CHF", 0, ErrFormat},
		{"0x10", "CHF", 0, ErrFormat},
		{" 1", "CHF", 0, ErrFormat},
		{"1.2.3", "CHF", 0, ErrFormat},
		{"NaN", "CHF", 0, ErrFormat},
		{"١", "CHF", 0, ErrFormat},
	} {
		got, err := Parse(c.text, c.currency)
		if !errors.Is(err, c.err) || got.Minor() != c.minor {
			t.Errorf("Parse(%.30q, %s) = %d, %v; want %d, %v", c.text, c.currency, got.Minor(), err, c.minor, c.err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("-12.50", "CHF")
	f.Add("1", "JPY")
	f.Add("0.001", "KWD")
	f.Fuzz(func(t *testing.T, text, currency string) {
		a, err := Parse(text, currency)
		if err != nil {
			return
		}
		again, err := Parse(a.Decimal(), currency)
		if err != nil || again != a {
			t.Errorf("%q became %v, then %v, %v", text, a, again, err)
		}
	})
}

// amount prefers values near the limits, where mistakes hide.
func amount(r *rand.Rand) int64 {
	switch r.IntN(4) {
	case 0:
		return r.Int64N(2001) - 1000
	case 1:
		return math.MaxInt64 - r.Int64N(1000)
	case 2:
		return -math.MaxInt64 + r.Int64N(1000)
	default:
		return max(int64(r.Uint64()), -math.MaxInt64)
	}
}

// The results must equal those of unbounded integers, or be refused exactly
// when they do not fit.
func TestArithmeticProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	limit := big.NewInt(math.MaxInt64)
	overflows := 0
	for range 200_000 {
		a, b := must(t, amount(r), "CHF"), must(t, amount(r), "CHF")
		x, y := big.NewInt(a.Minor()), big.NewInt(b.Minor())
		for _, c := range []struct {
			name string
			op   func(Amount) (Amount, error)
			want *big.Int
		}{
			{"+", a.Add, new(big.Int).Add(x, y)},
			{"-", a.Sub, new(big.Int).Sub(x, y)},
		} {
			got, err := c.op(b)
			if c.want.CmpAbs(limit) > 0 {
				overflows++
				if !errors.Is(err, ErrOverflow) || got != (Amount{}) {
					t.Fatalf("%v %s %v = %v, %v; want overflow", a, c.name, b, got, err)
				}
			} else if err != nil || got.Minor() != c.want.Int64() || got.Currency() != "CHF" {
				t.Fatalf("%v %s %v = %v, %v; want %v", a, c.name, b, got, err, c.want)
			}
		}
		if got, err := a.Compare(b); err != nil || got != x.Cmp(y) {
			t.Fatalf("compare %v %v = %d, %v", a, b, got, err)
		}
	}
	if overflows == 0 {
		t.Error("no overflow was tested")
	}
}

func TestAllocateProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 50_000 {
		a := must(t, amount(r), "EUR")
		weights := make([]int64, 1+r.IntN(12))
		total := new(big.Int)
		for i := range weights {
			if weights[i] = r.Int64N(100); r.IntN(4) == 0 {
				weights[i] = math.MaxInt64 - r.Int64N(100)
			}
			total.Add(total, big.NewInt(weights[i]))
		}
		parts, err := a.Allocate(weights)
		if total.Sign() == 0 {
			if !errors.Is(err, ErrWeights) {
				t.Fatal(weights, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(a, weights, err)
		}
		sum := new(big.Int)
		for i, p := range parts {
			sum.Add(sum, big.NewInt(p.Minor()))
			// |part*total - amount*weight| < total: less than one unit off.
			off := new(big.Int).Mul(big.NewInt(p.Minor()), total)
			off.Sub(off, new(big.Int).Mul(big.NewInt(a.Minor()), big.NewInt(weights[i])))
			if off.CmpAbs(total) >= 0 || p.Currency() != "EUR" || p.Scale() != 2 {
				t.Fatalf("%v by %v: part %d is %v", a, weights, i, p)
			}
		}
		if sum.Cmp(big.NewInt(a.Minor())) != 0 {
			t.Fatalf("%v by %v adds up to %v", a, weights, sum)
		}
	}
}

func TestAllocate(t *testing.T) {
	year := must(t, 100_000, "CHF") // CHF 1000 over 12 equal months
	parts, err := year.Allocate(slices.Repeat([]int64{1}, 12))
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range parts {
		if want := map[bool]int64{true: 8334, false: 8333}[i < 4]; p.Minor() != want {
			t.Errorf("month %d: %v", i+1, p)
		}
	}
	for _, weights := range [][]int64{nil, {}, {0, 0}, {2, -1}} {
		if _, err := year.Allocate(weights); !errors.Is(err, ErrWeights) {
			t.Errorf("%v: %v", weights, err)
		}
	}
	if _, err := (Amount{}).Allocate([]int64{1}); !errors.Is(err, ErrCurrency) {
		t.Error(err)
	}
}

func TestMismatch(t *testing.T) {
	chf := must(t, 100, "CHF")
	old, err := Restore(100, "CHF", 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []Amount{must(t, 100, "EUR"), old, {}} {
		_, add := chf.Add(other)
		_, sub := other.Sub(chf)
		_, compare := chf.Compare(other)
		for _, err := range []error{add, sub, compare} {
			if !errors.Is(err, ErrMismatch) {
				t.Errorf("%v with %v: %v", chf, other, err)
			}
		}
	}
	if _, err := (Amount{}).Add(Amount{}); !errors.Is(err, ErrMismatch) {
		t.Error(err)
	}
	if _, err := New(math.MinInt64, "CHF"); !errors.Is(err, ErrOverflow) {
		t.Error(err)
	}
	if _, err := Restore(1, "CHF", 19); !errors.Is(err, ErrCurrency) {
		t.Error(err)
	}
}

func TestDecimal(t *testing.T) {
	for want, a := range map[string]Amount{
		"CHF 0.05": must(t, 5, "CHF"), "CHF -0.05": must(t, -5, "CHF"), "JPY -7": must(t, -7, "JPY"),
		"KWD 1.000": must(t, 1000, "KWD"), "CHF -92233720368547758.07": must(t, -math.MaxInt64, "CHF"),
	} {
		if a.String() != want {
			t.Errorf("%q, want %q", a, want)
		}
	}
}

func TestCurrencies(t *testing.T) {
	list, count := Currencies(), 0
	for _, codes := range byScale {
		count += len(strings.Fields(codes))
	}
	if count != len(list) || !slices.IsSorted(list) {
		t.Errorf("%d codes, %d unique", count, len(list))
	}
	for _, code := range list {
		if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(code) {
			t.Errorf("%q", code)
		}
	}
}

// Binary floating point must not enter this package.
func TestNoFloats(t *testing.T) {
	for _, name := range []string{"money.go", "currency.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := regexp.MustCompile(`float(32|64)|big\.(Float|Rat)|ParseFloat`).Find(src); found != nil {
			t.Errorf("%s uses %s", name, found)
		}
	}
}
