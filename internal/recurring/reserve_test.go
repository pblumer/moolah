package recurring

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
)

// TestReserve compares with testdata/reserves.py, which calculates without
// this code.
func TestReserve(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("testdata/reserves.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Interval int
		Due      ledger.Date
		Amount   int64
		Today    ledger.Date
		Paid     []ledger.Date
		Expected *struct {
			Previous, Next ledger.Date
			Monthly, Now   int64
			Months         int
		}
	}
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		amount, err := money.New(c.Amount, "CHF")
		if err != nil {
			t.Fatal(err)
		}
		k := Known{Recurring: Recurring{Schedule: Schedule{Interval: c.Interval, Due: c.Due}, Amount: amount}}
		for _, day := range c.Paid {
			k.Paid = append(k.Paid, Payment{Date: day, Amount: amount})
		}
		r, ok := k.Reserve(c.Today)
		if ok != (c.Expected != nil) {
			t.Errorf("%s: reserve %v", c.Name, ok)
			continue
		}
		if !ok {
			continue
		}
		e := c.Expected
		if r.Previous != e.Previous || r.Next != e.Next || r.Monthly.Minor() != e.Monthly || r.Months != e.Months || r.Now.Minor() != e.Now ||
			r.Expected != amount {
			t.Errorf("%s: %s %s %s %d %s, want %+v", c.Name, r.Previous, r.Next, r.Monthly, r.Months, r.Now, *e)
		}
	}
}
