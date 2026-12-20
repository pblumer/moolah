package recurring

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
)

// contract is a recurring payment of an invented household.
type contract struct {
	name     string
	interval int
	day      int // of the month
	month    int // of the first payment
	years    int // how long ago it began
	amount   int64
	// What makes it harder
	varies  int64 // percent up or down
	rises   bool  // every January
	late    int   // paid by hand, up to so many days later
	missing int   // percent of the payments
	extra   bool  // a bonus of another amount in December
	ended   bool  // half a year before the end
	with    string
}

var contracts = []contract{
	{name: "rent", interval: 1, day: 1, years: 3, amount: 180000},
	{name: "salary", interval: 1, day: 25, years: 3, amount: 620000, rises: true, extra: true},
	{name: "health insurance", interval: 1, day: 31, years: 3, amount: 38540, rises: true},
	{name: "phone", interval: 1, day: 12, years: 3, amount: 5900, varies: 20},
	{name: "streaming", interval: 1, day: 17, years: 2, amount: 1890, rises: true},
	{name: "gym, new", interval: 1, day: 5, years: 0, amount: 8900},
	{name: "credit, by hand", interval: 1, day: 8, years: 2, amount: 25000, late: 9},
	{name: "cleaning, with gaps", interval: 1, day: 20, years: 2, amount: 12000, missing: 20},
	{name: "internet", interval: 2, day: 10, month: 1, years: 3, amount: 9800},
	{name: "electricity", interval: 3, day: 15, month: 2, years: 3, amount: 21000, varies: 35},
	{name: "water", interval: 3, day: 28, month: 1, years: 2, amount: 9000, varies: 15, late: 9},
	{name: "taxes, with gaps", interval: 3, day: 31, month: 3, years: 3, amount: 150000, missing: 15},
	{name: "third pillar", interval: 6, day: 2, month: 1, years: 3, amount: 300000},
	{name: "car insurance", interval: 12, day: 1, month: 1, years: 3, amount: 84000, rises: true, late: 5},
	{name: "household insurance", interval: 12, day: 15, month: 8, years: 3, amount: 31000, rises: true},
	{name: "club", interval: 12, day: 20, month: 5, years: 2, amount: 12000, late: 25},
	{name: "app one", interval: 1, day: 3, years: 2, amount: 1200, with: "app store"},
	{name: "app two", interval: 1, day: 21, years: 2, amount: 450, with: "app store"},
	{name: "old magazine", interval: 1, day: 9, years: 3, amount: 990, ended: true},
}

// shop is visited without any plan.
type shop struct {
	name     string
	perYear  int
	from, to int64
	price    int64 // always the same one
}

var shops = []shop{
	{name: "supermarket", perYear: 110, from: 800, to: 18000}, {name: "corner shop", perYear: 60, from: 300, to: 4000},
	{name: "bakery", perYear: 70, price: 420}, {name: "parking", perYear: 20, price: 600}, {name: "hairdresser", perYear: 9, from: 5500, to: 7500},
	{name: "restaurant", perYear: 12, from: 3000, to: 16000}, {name: "petrol", perYear: 14, from: 4500, to: 9800},
	{name: "books", perYear: 6, from: 1500, to: 7000}, {name: "clothes", perYear: 4, from: 4000, to: 25000},
	{name: "furniture", perYear: 1, from: 9000, to: 90000}, {name: "pharmacy", perYear: 5, from: 900, to: 6000},
	{name: "cinema", perYear: 5, price: 3800}, {name: "doctor", perYear: 3, from: 9000, to: 35000},
	{name: "dentist", perYear: 2, from: 14000, to: 60000}, {name: "hotel", perYear: 2, from: 20000, to: 90000},
	{name: "gifts", perYear: 3, from: 2000, to: 12000}, {name: "garden centre", perYear: 4, from: 1500, to: 20000},
	{name: "trains", perYear: 25, from: 300, to: 9000}, {name: "electronics", perYear: 2, from: 3000, to: 150000},
	{name: "pizza delivery", perYear: 12, from: 2500, to: 5500},
}

var testEnd = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)

func francs(minor int64) money.Amount {
	a, err := money.New(minor, "CHF")
	if err != nil {
		panic(err)
	}
	return a
}

// household invents three years. The bank books on working days only.
func household(seed uint64) (payments []Payment) {
	r := rand.New(rand.NewPCG(seed, 7))
	add := func(name string, day time.Time, amount int64) {
		if day.After(testEnd) || day.Before(testEnd.AddDate(-3, 0, 0)) {
			return
		}
		payments = append(payments, Payment{fmt.Sprintf("%s %04d", name, len(payments)), ledger.Date(day.Format(time.DateOnly)), "bank", name, "category", francs(amount)})
	}
	working := func(day time.Time) time.Time {
		for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			day = day.AddDate(0, 0, 1)
		}
		return day
	}
	for _, c := range contracts {
		name := c.name
		if c.with != "" {
			name = c.with
		}
		begin := time.Date(testEnd.Year()-c.years, time.Month(max(c.month, 1)), 1, 0, 0, 0, 0, time.UTC)
		if c.years == 0 {
			begin = testEnd.AddDate(0, -4, -29)
		}
		amount := c.amount
		for at := begin; !at.After(testEnd); at = at.AddDate(0, c.interval, 0) {
			if c.rises && at.Month() == 1 && at.After(begin) {
				amount += amount * int64(1+r.IntN(6)) / 100
			}
			if c.ended && at.After(testEnd.AddDate(0, -6, 0)) || r.IntN(100) < c.missing {
				continue
			}
			day := at.AddDate(0, 0, min(c.day, at.AddDate(0, 1, -1).Day())-1)
			if c.late > 0 {
				day = day.AddDate(0, 0, r.IntN(c.late+1))
			}
			paid := amount
			if c.varies > 0 {
				paid += amount * (r.Int64N(2*c.varies+1) - c.varies) / 100
			}
			add(name, working(day), paid)
			if c.extra && at.Month() == 12 {
				add(name, working(at.AddDate(0, 0, 14)), amount*9/10)
			}
		}
	}
	for _, s := range shops {
		for range s.perYear * 3 {
			amount := s.price
			if amount == 0 {
				amount = (s.from + r.Int64N(s.to-s.from)) / 5 * 5
			}
			add(s.name, testEnd.AddDate(0, 0, -r.IntN(3*365)), amount)
		}
	}
	r.Shuffle(len(payments), func(i, j int) { payments[i], payments[j] = payments[j], payments[i] })
	return payments
}

// count compares what was found with the contracts.
func count(payments []Payment) (right, missed, wrong []string) {
	found := detect(payments, map[string]ledger.Date{"bank": ledger.Date(testEnd.Format(time.DateOnly))})
	for _, c := range contracts {
		if c.ended {
			continue
		}
		name := c.name
		if c.with != "" {
			name = c.with
		}
		i := slices.IndexFunc(found, func(s Series) bool {
			due := Schedule{c.interval, ledger.Date(time.Date(2026, time.Month(max(c.month, 1)), min(c.day, 28), 0, 0, 0, 0, time.UTC).Format(time.DateOnly))}
			_, away := due.rhythm().nearest(read(s.Due))
			return s.Last().Counterparty == name && s.Interval == c.interval && away <= 3+c.late && (c.with == "" || s.Last().Amount.Minor() == c.amount)
		})
		if i < 0 {
			missed = append(missed, c.name)
			continue
		}
		right = append(right, c.name)
		found = slices.Delete(found, i, i+1)
	}
	for _, s := range found {
		wrong = append(wrong, fmt.Sprintf("%s every %d months, %d payments", s.Last().Counterparty, s.Interval, len(s.Payments)))
	}
	return right, missed, wrong
}

// TestDetect counts right, missed and wrong candidates in invented households.
// The limits in detect.go were chosen with the seeds from 1000 to 1199, which
// are not used here. If a change of the rules moves these numbers, compare
// them and write them down again, also in docs/development.md.
func TestDetect(t *testing.T) {
	const households = 100
	var right, missed, wrong []string
	for seed := range uint64(households) {
		r, m, w := count(household(1 + seed))
		right, missed, wrong = append(right, r...), append(missed, m...), append(wrong, w...)
	}
	slices.Sort(missed)
	slices.Sort(wrong)
	t.Logf("%d of %d found, %d missed, %d wrong\nmissed: %s\nwrong: %s", len(right), households*(len(contracts)-1), len(missed), len(wrong),
		strings.Join(missed, ", "), strings.Join(wrong, "\n"))
	if got := [3]int{len(right), len(missed), len(wrong)}; got != [3]int{1771, 29, 38} {
		t.Errorf("right, missed and wrong: %v", got)
	}
}

// TestDetectTwice makes sure that neither the order nor a map matters.
func TestDetectTwice(t *testing.T) {
	payments := household(1)
	reach := map[string]ledger.Date{"bank": "2026-11-30"}
	want := detect(payments, reach)
	slices.Reverse(payments)
	if got := detect(payments, reach); len(got) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// each makes payments of 10 francs.
func each(days ...ledger.Date) (out []Payment) {
	for i, d := range days {
		out = append(out, Payment{fmt.Sprint(i), d, "bank", "A", "c", francs(1000)})
	}
	return out
}

func TestLimits(t *testing.T) {
	for name, c := range map[string]struct {
		payments []Payment
		until    ledger.Date
		want     Schedule
	}{
		"two are not enough":            {each("2026-01-05", "2026-02-05"), "2026-02-10", Schedule{}},
		"three months":                  {each("2026-01-05", "2026-02-05", "2026-03-05"), "2026-03-10", Schedule{1, "2026-03-05"}},
		"end of the month":              {each("2026-01-31", "2026-02-28", "2026-03-31", "2026-04-30"), "2026-05-01", Schedule{1, "2026-03-31"}},
		"around the turn of the month":  {each("2026-01-31", "2026-03-02", "2026-03-31", "2026-05-01"), "2026-05-02", Schedule{1, "2026-05-01"}},
		"one month is missing":          {each("2026-01-05", "2026-02-05", "2026-04-05"), "2026-04-10", Schedule{1, "2026-04-05"}},
		"every second month":            {each("2026-01-05", "2026-03-05", "2026-05-05"), "2026-05-10", Schedule{2, "2026-05-05"}},
		"two years":                     {each("2024-02-29", "2025-02-28"), "2025-03-01", Schedule{12, "2024-02-29"}},
		"still possible after a gap":    {each("2026-01-05", "2026-02-05", "2026-03-05"), "2026-05-20", Schedule{1, "2026-03-05"}},
		"ended":                         {each("2026-01-05", "2026-02-05", "2026-03-05"), "2026-05-21", Schedule{}},
		"a pause, then only two":        {each("2026-01-05", "2026-02-05", "2026-03-05", "2026-07-05", "2026-08-05"), "2026-08-10", Schedule{}},
		"another payment in between":    {each("2026-01-05", "2026-01-20", "2026-02-05", "2026-03-05"), "2026-03-10", Schedule{}},
		"too irregular":                 {each("2026-01-05", "2026-02-12", "2026-03-05"), "2026-03-10", Schedule{}},
		"another interval than offered": {each("2026-01-05", "2026-05-05", "2026-09-05"), "2026-09-10", Schedule{}},
	} {
		got := detect(c.payments, map[string]ledger.Date{"bank": c.until})
		if (len(got) == 0) != (c.want == Schedule{}) || len(got) > 1 || len(got) == 1 && got[0].Schedule != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestBetween(t *testing.T) {
	for _, c := range []struct {
		schedule Schedule
		from, to ledger.Date
		want     []ledger.Date
	}{
		{Schedule{1, "2026-08-31"}, "2026-01-31", "2026-03-31", []ledger.Date{"2026-01-31", "2026-02-28", "2026-03-31"}},
		{Schedule{1, "2026-08-31"}, "2027-02-01", "2027-02-27", nil},
		{Schedule{12, "2024-02-29"}, "2027-01-01", "2028-12-31", []ledger.Date{"2027-02-28", "2028-02-29"}},
		{Schedule{3, "2030-12-01"}, "2026-11-30", "2027-03-01", []ledger.Date{"2026-12-01", "2027-03-01"}},
	} {
		if got := c.schedule.Between(c.from, c.to); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %v, want %v", c, got, c.want)
		}
	}
}

func TestMatch(t *testing.T) {
	series := func(category string, interval int, amount int64, ids ...string) (s Series) {
		s.Interval = interval
		for _, id := range ids {
			s.Payments = append(s.Payments, Payment{id, "2026-01-01", "bank", "Shop", category, francs(amount)})
		}
		return s
	}
	decision := func(id, category string, interval int, amount int64, payments ...string) Recurring {
		return Recurring{ID: id, Counterparty: "SHOP", CategoryID: category, Schedule: Schedule{Interval: interval}, Amount: francs(amount), Payments: payments}
	}
	for name, c := range map[string]struct {
		decided []Recurring
		found   []Series
		want    []string
	}{
		"same payments, changed decision": {[]Recurring{decision("x", "c", 12, 1, "1")}, []Series{series("c", 1, 500, "1", "2")}, []string{"x"}},
		"most in common":                  {[]Recurring{decision("x", "c", 1, 5, "1"), decision("y", "c", 1, 5, "2", "3")}, []Series{series("c", 1, 5, "1", "2", "3")}, []string{"y"}},
		"another part of a transaction":   {[]Recurring{decision("x", "c", 1, 5, "1", "2", "3")}, []Series{series("d", 1, 5, "1", "2", "3"), series("c", 1, 5, "1", "2", "3")}, []string{"", "x"}},
		"another category since":          {[]Recurring{decision("x", "c", 1, 5, "1", "2", "3")}, []Series{series("d", 1, 5, "1", "2", "3")}, []string{"x"}},
		"by hand, closest amount":         {[]Recurring{decision("x", "c", 1, 900)}, []Series{series("c", 1, 100, "1"), series("c", 1, 1000, "2")}, []string{"", "x"}},
		"by hand, other interval":         {[]Recurring{decision("x", "c", 12, 100)}, []Series{series("c", 1, 100, "1")}, []string{""}},
		"new payments after the old ones": {[]Recurring{decision("x", "c", 1, 100, "1", "2", "3")}, []Series{series("c", 1, 120, "4", "5", "6")}, []string{"x"}},
		"a second contract":               {[]Recurring{decision("x", "c", 1, 100, "1", "2")}, []Series{series("c", 1, 100, "1", "2", "3"), series("c", 1, 200, "4", "5", "6")}, []string{"x", ""}},
	} {
		if got := match(c.decided, c.found); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
