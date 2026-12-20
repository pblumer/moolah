package budget

import (
	"math/rand/v2"
	"testing"

	"github.com/pblumer/moolah/internal/money"
)

func chf(t *testing.T, text string) money.Amount {
	t.Helper()
	a, err := money.Parse(text, "CHF")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAverage(t *testing.T) {
	for _, c := range []struct {
		sum          string
		n            int
		exact, round string
	}{{"100", 3, "33.33", "30.00"}, {"0.05", 2, "0.03", "10.00"}, {"15", 1, "15.00", "20.00"}, {"14.99", 1, "14.99", "10.00"},
		{"0.01", 24, "0.00", "10.00"}, {"0", 5, "0.00", "0.00"}, {"-100", 3, "-33.33", "-30.00"}, {"10000000000000", 1, "10000000000000.00", "10000000000000.00"}} {
		exact, err := average(chf(t, c.sum), c.n, false)
		if err != nil {
			t.Fatal(err)
		}
		round, err := average(chf(t, c.sum), c.n, true)
		if err != nil || exact.Decimal() != c.exact || round.Decimal() != c.round {
			t.Errorf("%s / %d: %s, %s, %v", c.sum, c.n, exact, round, err)
		}
	}
	yen, err := money.New(149, "JPY")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := average(yen, 1, true); err != nil || got.Decimal() != "150" {
		t.Error(got, err)
	}
	if _, err := average(chf(t, "90000000000000"), 1, true); err == nil {
		t.Error("more than a line can have")
	}
}

// TestSeasonal counts how often chance looks like a season, and how often a
// real one is recognized.
func TestSeasonal(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	const tries = 2000
	// Each kind returns the amount of a month; the same one for both years.
	kinds := []struct {
		name       string
		amount     func(month int) float64
		from, upTo int // of 2000
	}{
		{"even spending", func(int) float64 { return 300 * (0.7 + 0.6*random.Float64()) }, 0, 0},
		{"very uneven spending", func(int) float64 { return 300 * random.Float64() }, 0, 60},
		{"a purchase in one month out of four", func(int) float64 {
			if random.IntN(4) > 0 {
				return 0
			}
			return 100 + 300*random.Float64()
		}, 0, 20},
		{"presents in December", func(m int) float64 {
			if m == 11 {
				return 600 * (0.8 + 0.4*random.Float64())
			}
			return 40 * (0.6 + 0.8*random.Float64())
		}, 1990, tries},
		{"heating", func(m int) float64 {
			return []float64{200, 180, 140, 80, 30, 10, 10, 10, 30, 80, 140, 190}[m] * (0.8 + 0.4*random.Float64())
		}, 1990, tries},
	}
	for _, k := range kinds {
		found := 0
		for range tries {
			var years [2][Months]money.Amount
			for y := range years {
				for m := range years[y] {
					a, err := money.New(int64(100*k.amount(m)), "CHF")
					if err != nil {
						t.Fatal(err)
					}
					years[y][m] = a
				}
			}
			if seasonal(years) {
				found++
			}
		}
		t.Logf("%s: %d of %d", k.name, found, tries)
		if found < k.from || found > k.upTo {
			t.Errorf("%s: %d of %d have a season", k.name, found, tries)
		}
	}
	var none [2][Months]money.Amount
	for y := range none {
		for m := range none[y] {
			none[y][m] = chf(t, "0")
		}
	}
	if seasonal(none) {
		t.Error("nothing has a season")
	}
}
