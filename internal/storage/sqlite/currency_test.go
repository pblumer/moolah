package sqlite

import (
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

func (b book) rate(t *testing.T, date, base, value, quote string) ledger.Rate {
	t.Helper()
	r, err := b.AddRate(t.Context(), b.scope, uuid.New().String(), ledger.Date(date), base, quote, value, "Bank")
	if err != nil {
		t.Fatal(date, err)
	}
	return r
}

func (b book) month(t *testing.T, month string) ledger.Month {
	t.Helper()
	m, err := b.Month(t.Context(), b.scope, month)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (b book) worth(t *testing.T, date string) ledger.Worth {
	t.Helper()
	w, err := b.Worth(t.Context(), b.scope, ledger.Date(date))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func exchange(from, to, date, amount, arrived string) ledger.Input {
	return ledger.Input{Kind: ledger.Exchange, Date: ledger.Date(date), AccountID: from, ToAccountID: to, Amount: amount, ToAmount: arrived}
}

func opening(account, date, amount string) ledger.Input {
	return ledger.Input{Kind: ledger.OpeningBalance, Date: ledger.Date(date), AccountID: account, Amount: amount}
}

func earn(account, date, category, amount string) ledger.Input {
	in := spend(account, date, category, amount)
	in.Kind = ledger.Earning
	return in
}

// TestExchange uses the example of ADR-0010.
func TestExchange(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	franc, euro := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "EUR")
	second := b.account(t, ledger.Asset, "CHF")
	food := b.account(t, ledger.Expense, "")
	h := b.record(t, exchange(franc, euro, "2026-01-05", "95", "100"))
	if h.Amount != amount(t, "95.00", "CHF") || h.ToAmount != amount(t, "100.00", "EUR") || h.AccountID != franc || h.ToAccountID != euro {
		t.Fatalf("%+v", h)
	}
	entry, err := b.Entry(t.Context(), b.scope, h.Version)
	if err != nil || len(entry.Postings) != 4 || entry.Postings[2].AccountID != entry.Postings[3].AccountID ||
		entry.Postings[2].Amount != amount(t, "95", "CHF") || entry.Postings[3].Amount != amount(t, "-100", "EUR") {
		t.Fatalf("%+v %v", entry, err)
	}
	check := func(step, francs, euros string) {
		t.Helper()
		for account, want := range map[string]string{franc: francs, euro: euros} {
			items := b.list(t, account, false)
			if want == "" && len(items) == 0 {
				continue
			}
			if len(items) != 1 || items[0].Change.Decimal() != want || items[0].Balance.Decimal() != want {
				t.Errorf("%s: %+v, want %s", step, items, want)
			}
		}
	}
	check("recorded", "-95.00", "100.00")
	if h, err = b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, h.Version, exchange(franc, euro, "2026-01-05", "95", "101.5")); err != nil || len(h.Versions) != 2 {
		t.Fatal(h, err)
	}
	check("corrected", "-95.00", "101.50")
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), h.ID, h.Version); err != nil {
		t.Fatal(err)
	}
	check("deleted", "", "")

	same := exchange(franc, second, "2026-01-05", "95", "95")
	across := ledger.Input{Kind: ledger.Transfer, Date: "2026-01-05", AccountID: franc, ToAccountID: euro, Amount: "95"}
	without := exchange(franc, euro, "2026-01-05", "95", "")
	transfer := across
	transfer.ToAccountID, transfer.ToAmount = second, "95"
	home := spend(franc, "2026-01-05", food, "5")
	home.OriginalAmount, home.OriginalCurrency = "5", "CHF"
	half := spend(franc, "2026-01-05", food, "5")
	half.OriginalAmount = "5"
	moved := exchange(franc, euro, "2026-01-05", "95", "100")
	moved.OriginalAmount, moved.OriginalCurrency = "5", "USD"
	for name, c := range map[string]struct {
		in   ledger.Input
		want error
	}{
		"same currency": {same, ledger.ErrTransaction}, "transfer between currencies": {across, ledger.ErrTransaction},
		"no second amount": {without, ledger.ErrTransaction}, "transfer with second amount": {transfer, ledger.ErrTransaction},
		"zero": {exchange(franc, euro, "2026-01-05", "95", "0"), ledger.ErrPostings}, "negative": {exchange(franc, euro, "2026-01-05", "-1", "1"), ledger.ErrPostings},
		"too precise":      {exchange(franc, euro, "2026-01-05", "95", "1.234"), money.ErrPrecision},
		"to a category":    {exchange(franc, food, "2026-01-05", "95", "100"), ledger.ErrAccount},
		"original at home": {home, ledger.ErrTransaction}, "original without currency": {half, ledger.ErrTransaction},
		"original of an exchange": {moved, ledger.ErrTransaction},
	} {
		if _, err := b.Record(t.Context(), b.scope, uuid.New().String(), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestOriginalAmount(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	card, food := b.account(t, ledger.Liability, "CHF"), b.account(t, ledger.Expense, "")
	in := spend(card, "2026-01-05", food, "9.65")
	in.OriginalAmount, in.OriginalCurrency = "1500", "JPY"
	h := b.record(t, in)
	if h.Original != amount(t, "1500", "JPY") || h.Amount != amount(t, "9.65", "CHF") {
		t.Fatalf("%+v", h)
	}
	if m := b.month(t, "2026-01"); m.Foreign || m.Expenses.Decimal() != "9.65" || len(m.Unconverted) != 0 {
		t.Errorf("only what was charged counts: %+v", m)
	}
	// Changing only the original amount is a correction, too.
	in.OriginalAmount = "1600"
	h, err := b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, h.Version, in)
	if err != nil || len(h.Versions) != 2 || h.Original.Decimal() != "1600" || h.Versions[0].Original.Decimal() != "1500" {
		t.Fatalf("%+v %v", h, err)
	}
	if h, err = b.Delete(t.Context(), b.scope, uuid.New().String(), h.ID, h.Version); err != nil || h.Original.Decimal() != "1600" {
		t.Fatalf("%+v %v", h, err)
	}
}

// TestConvertedMonth has results calculated by hand:
//
//	expenses    1.10 EUR at 0.95 = 1.045, rounded 1.05, twice; plus 50.00
//	income      200.00 EUR at 0.95 = 190.00
//	value       before 10000 + 1000 at 0.90 = 10900.00
//	            after  9855 + 1297.80 at 1.00 = 11152.80
//	difference  252.80 - (190.00 - 52.10) = 114.90
func TestConvertedMonth(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	franc, euro := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "EUR")
	food, rent, wage := b.account(t, ledger.Expense, ""), b.account(t, ledger.Expense, ""), b.account(t, ledger.Income, "")
	b.record(t, opening(franc, "2025-12-31", "10000"))
	b.record(t, opening(euro, "2025-12-31", "1000"))
	b.record(t, exchange(franc, euro, "2026-01-05", "95", "100"))
	b.record(t, spend(euro, "2026-01-10", food, "1.10"))
	b.record(t, spend(euro, "2026-01-12", food, "1.10"))
	b.record(t, spend(franc, "2026-01-12", rent, "50"))
	b.record(t, earn(euro, "2026-01-30", wage, "200"))
	gone := b.record(t, spend(euro, "2026-01-01", food, "77"))
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), gone.ID, gone.Version); err != nil {
		t.Fatal(err)
	}

	// Without rates nothing is converted 1:1.
	m := b.month(t, "2026-01")
	if m.Expenses.Decimal() != "50.00" || m.Income.Sign() != 0 || m.Net.Decimal() != "-50.00" || m.Difference != nil || !m.Foreign || len(m.Rates) != 0 ||
		len(m.Unconverted) != 1 || m.Unconverted[0].Expenses != amount(t, "2.20", "EUR") || m.Unconverted[0].Income != amount(t, "200", "EUR") ||
		m.Unconverted[0].Net != amount(t, "197.80", "EUR") || !reflect.DeepEqual(m.Unconverted[0].Categories, []ledger.Part{{CategoryID: food, Amount: amount(t, "2.20", "EUR")}, {CategoryID: wage, Amount: amount(t, "200", "EUR")}}) {
		t.Errorf("without rates: %+v", m)
	}
	// What was deleted needs no rate and is not listed as missing.
	gone = b.record(t, spend(euro, "2026-02-01", food, "77"))
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), gone.ID, gone.Version); err != nil {
		t.Fatal(err)
	}
	if m := b.month(t, "2026-02"); len(m.Unconverted) != 0 {
		t.Errorf("deleted entries are missing: %+v", m.Unconverted)
	}
	if w := b.worth(t, "2026-01-31"); w.Total.Decimal() != "9855.00" || len(w.Accounts) != 1 || !slices.Equal(w.Unconverted, []money.Amount{amount(t, "1297.80", "EUR")}) {
		t.Errorf("without rates: %+v", w)
	}

	// A rate from the 11th on leaves out the expense of the 10th.
	late := b.rate(t, "2026-01-11", "EUR", "0.95", "CHF")
	m = b.month(t, "2026-01")
	if m.Expenses.Decimal() != "51.05" || m.Income.Decimal() != "190.00" || m.Difference != nil || len(m.Unconverted) != 1 || m.Unconverted[0].Expenses.Decimal() != "1.10" {
		t.Errorf("late rate: %+v", m)
	}
	if err := b.DeleteRate(t.Context(), b.scope, uuid.New().String(), late.ID); err != nil {
		t.Fatal(err)
	}

	first, middle, last := b.rate(t, "2025-12-31", "EUR", "0.90", "CHF"), b.rate(t, "2026-01-10", "EUR", "0.95", "CHF"), b.rate(t, "2026-01-31", "EUR", "1", "CHF")
	b.rate(t, "2026-01-12", "USD", "0.8", "EUR") // must not matter
	m = b.month(t, "2026-01")
	if m.Expenses.Decimal() != "52.10" || m.Income.Decimal() != "190.00" || m.Net.Decimal() != "137.90" || len(m.Unconverted) != 0 ||
		m.Difference == nil || m.Difference.Decimal() != "114.90" ||
		!reflect.DeepEqual(m.Categories, []ledger.Part{{CategoryID: food, Amount: amount(t, "2.10", "CHF")}, {CategoryID: rent, Amount: amount(t, "50", "CHF")}, {CategoryID: wage, Amount: amount(t, "190", "CHF")}}) {
		t.Errorf("%+v, difference %v", m, m.Difference)
	}
	if want := []ledger.UsedRate{{Rate: first}, {Rate: middle}, {Rate: last}}; !reflect.DeepEqual(m.Rates, want) {
		t.Errorf("used %v, want %v", m.Rates, want)
	}
	w := b.worth(t, "2026-01-31")
	if w.Total.Decimal() != "11152.80" || w.Accounts[euro].Decimal() != "1297.80" || len(w.Unconverted) != 0 || !reflect.DeepEqual(w.Rates, []ledger.UsedRate{{Rate: last}}) {
		t.Errorf("%+v", w)
	}

	// The last rate stays in use, with a warning after 31 days.
	for date, outdated := range map[string]bool{"2026-03-03": false, "2026-03-04": true} {
		if w := b.worth(t, date); w.Total.Decimal() != "11152.80" || len(w.Rates) != 1 || w.Rates[0].Outdated != outdated {
			t.Errorf("%s: %+v", date, w)
		}
	}

	// The inverse gives the same result; a correction changes the report.
	if err := b.DeleteRate(t.Context(), b.scope, uuid.New().String(), last.ID); err != nil {
		t.Fatal(err)
	}
	inverse := b.rate(t, "2026-01-31", "CHF", "0.5", "EUR")
	if w := b.worth(t, "2026-01-31"); w.Total.Decimal() != "12450.60" { // 9855 + 1297.80 * 2
		t.Errorf("%+v", w)
	}
	if _, err := b.CorrectRate(t.Context(), b.scope, uuid.New().String(), inverse.ID, "2", "Statement"); err != nil {
		t.Fatal(err)
	}
	if w := b.worth(t, "2026-01-31"); w.Total.Decimal() != "10503.90" || w.Rates[0].Source != "Statement" { // 9855 + 1297.80 / 2
		t.Errorf("%+v", w)
	}

	// An absurd rate is an error, not a wrong number.
	b.rate(t, "2026-02-01", "EUR", "9000000000000000000", "CHF")
	if _, err := b.Worth(t.Context(), b.scope, "2026-02-01"); !errors.Is(err, ledger.ErrTooLarge) {
		t.Error(err)
	}
}

func TestRates(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	b := h.shared
	op := uuid.New().String()
	add := func(b book, op, date, base, quote, value, source string) (ledger.Rate, error) {
		return b.AddRate(t.Context(), b.scope, op, ledger.Date(date), base, quote, value, source)
	}
	r, err := add(b, op, "2026-01-05", "EUR", "CHF", "0.950", " ECB ")
	if err != nil || r.Value.Decimal() != "0.950" || r.Source != "ECB" {
		t.Fatal(r, err)
	}
	if again, err := add(b, op, "2026-01-05", "EUR", "CHF", "0.950", " ECB "); err != nil || again != r {
		t.Error("repeated command:", again, err)
	}
	if _, err := add(b, op, "2026-01-05", "EUR", "CHF", "0.951", " ECB "); !errors.Is(err, ledger.ErrOperation) {
		t.Error(err)
	}
	for name, c := range map[string]struct {
		date, base, quote, value, source string
		want                             error
	}{
		"same day": {"2026-01-05", "EUR", "CHF", "1", "x", ledger.ErrRateExists}, "same day, inverse": {"2026-01-05", "CHF", "EUR", "1", "x", ledger.ErrRateExists},
		"no source": {"2026-01-06", "EUR", "CHF", "1", " ", ledger.ErrRate}, "bad source": {"2026-01-06", "EUR", "CHF", "1", "a\nb", ledger.ErrRate},
		"bad day": {"2026-02-30", "EUR", "CHF", "1", "x", ledger.ErrDate}, "zero": {"2026-01-06", "EUR", "CHF", "0", "x", money.ErrRate},
		"unknown currency": {"2026-01-06", "EUR", "XXX", "1", "x", money.ErrCurrency}, "same currency": {"2026-01-06", "EUR", "EUR", "1", "x", money.ErrRate},
	} {
		if _, err := add(b, uuid.New().String(), c.date, c.base, c.quote, c.value, c.source); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// Ben is faster than Anna, who must not overwrite the correction.
	fixed, err := h.ben.CorrectRate(t.Context(), h.ben.scope, uuid.New().String(), r.ID, "0.96", "ECB")
	if err != nil || fixed.Date != r.Date || fixed.ID == r.ID {
		t.Fatal(fixed, err)
	}
	if _, err := b.CorrectRate(t.Context(), b.scope, uuid.New().String(), r.ID, "0.97", "ECB"); !errors.Is(err, ledger.ErrConflict) {
		t.Error(err)
	}
	if err := b.DeleteRate(t.Context(), b.scope, uuid.New().String(), r.ID); !errors.Is(err, ledger.ErrConflict) {
		t.Error(err)
	}
	if list, err := b.Rates(t.Context(), b.scope); err != nil || !slices.Equal(list, []ledger.Rate{fixed}) {
		t.Error(list, err)
	}

	// Rates of one space are unknown in another, also in reports.
	private := h.private
	if list, err := private.Rates(t.Context(), private.scope); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
	if _, err := private.CorrectRate(t.Context(), private.scope, uuid.New().String(), fixed.ID, "1", "x"); !errors.Is(err, ledger.ErrNoRate) {
		t.Error(err)
	}
	if err := private.DeleteRate(t.Context(), private.scope, uuid.New().String(), fixed.ID); !errors.Is(err, ledger.ErrNoRate) {
		t.Error(err)
	}
	private.record(t, opening(private.account(t, ledger.Asset, "EUR"), "2026-01-06", "5"))
	if w := private.worth(t, "2026-01-06"); len(w.Unconverted) != 1 || len(w.Rates) != 0 {
		t.Errorf("used a rate of another space: %+v", w)
	}

	if _, err := h.store.db.Exec("UPDATE membership SET role = 'viewer' WHERE person_id = 'ben'"); err != nil {
		t.Fatal(err)
	}
	viewer, err := space.NewService(h.store).Authorize(t.Context(), "ben", b.scope.SpaceID(), space.View)
	if err != nil {
		t.Fatal(err)
	}
	asViewer := book{b.Service, b.store, viewer}
	_, err1 := add(asViewer, uuid.New().String(), "2026-01-07", "EUR", "CHF", "1", "x")
	_, err2 := b.CorrectRate(t.Context(), viewer, uuid.New().String(), fixed.ID, "1", "x")
	err3 := b.DeleteRate(t.Context(), viewer, uuid.New().String(), fixed.ID)
	for _, err := range []error{err1, err2, err3} {
		if !errors.Is(err, space.ErrForbidden) {
			t.Error("a viewer changed a rate:", err)
		}
	}

	for statement, want := range map[string]string{
		"UPDATE rate SET units = 1 WHERE ended_at IS NULL":                            "can only end",
		"UPDATE rate SET ended_at = NULL, ended_by = NULL WHERE ended_at IS NOT NULL": "can only end",
		"DELETE FROM rate": "cannot be deleted",
	} {
		if _, err := h.store.db.Exec(statement); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", statement, err)
		}
	}
}

// TestRandomCurrencies compares reports with a model that uses fractions.
func TestRandomCurrencies(t *testing.T) {
	t.Parallel()
	s := newVolumeStore(t)
	b := newBook(t, s, "anna")
	r := rand.New(rand.NewPCG(10, 6))
	currencies := []string{"CHF", "EUR", "JPY"}
	units := map[string]int64{"CHF": 100, "EUR": 100, "JPY": 1}
	accounts := map[string]string{}
	for _, c := range currencies {
		accounts[c] = b.account(t, ledger.Asset, c)
	}
	food, wage := b.account(t, ledger.Expense, ""), b.account(t, ledger.Income, "")
	day := func() string { return fmt.Sprintf("2026-%02d-%02d", 1+r.IntN(3), 1+r.IntN(28)) }

	// The value of one unit in francs, by day; from the first day on.
	rates := map[string]map[string]*big.Rat{"EUR": {}, "JPY": {}}
	for currency, byDay := range rates {
		for _, date := range append([]string{"2025-12-31"}, day(), day(), day(), day()) {
			if byDay[date] != nil {
				continue
			}
			value := big.NewRat(1+r.Int64N(2_000_000), 1_000_000)
			text := value.FloatString(6)
			if r.IntN(3) == 0 {
				b.rate(t, date, "CHF", text, currency)
				byDay[date] = new(big.Rat).Inv(value)
			} else {
				b.rate(t, date, currency, text, "CHF")
				byDay[date] = value
			}
		}
	}
	// In centimes, halves away from zero.
	francs := func(minor int64, currency, date string) int64 {
		if currency == "CHF" {
			return minor
		}
		best := ""
		for d := range rates[currency] {
			if d <= date && d > best {
				best = d
			}
		}
		exact := new(big.Rat).Mul(big.NewRat(minor*100, units[currency]), rates[currency][best])
		sign := int64(exact.Sign())
		exact.Abs(exact).Add(exact, big.NewRat(1, 2))
		return sign * new(big.Int).Quo(exact.Num(), exact.Denom()).Int64()
	}
	type flow struct {
		date, currency string
		minor          int64
		kind           string
	}
	var flows []flow
	text := func(minor int64, currency string) string {
		return big.NewRat(minor, units[currency]).FloatString(map[int64]int{100: 2, 1: 0}[units[currency]])
	}
	for range rounds(250) {
		date, currency, minor := day(), currencies[r.IntN(3)], 1+r.Int64N(1_000_000)
		var h ledger.History
		var added []flow
		switch r.IntN(3) {
		case 0:
			h = b.record(t, spend(accounts[currency], date, food, text(minor, currency)))
			added = []flow{{date, currency, -minor, "expense"}}
		case 1:
			h = b.record(t, earn(accounts[currency], date, wage, text(minor, currency)))
			added = []flow{{date, currency, minor, "income"}}
		default:
			to, arrived := currencies[r.IntN(3)], 1+r.Int64N(1_000_000)
			if to == currency {
				continue
			}
			h = b.record(t, exchange(accounts[currency], accounts[to], date, text(minor, currency), text(arrived, to)))
			added = []flow{{date, currency, -minor, "exchange"}, {date, to, arrived, "exchange"}}
		}
		if r.IntN(5) == 0 {
			if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), h.ID, h.Version); err != nil {
				t.Fatal(err)
			}
			continue
		}
		flows = append(flows, added...)
	}
	worth := func(date string) (total int64) {
		for _, currency := range currencies {
			var sum int64
			for _, f := range flows {
				if f.currency == currency && f.date <= date {
					sum += f.minor
				}
			}
			if sum != 0 {
				total += francs(sum, currency, date)
			}
		}
		return total
	}

	for month, last := range map[string]string{"2026-01": "2026-01-31", "2026-02": "2026-02-28", "2026-03": "2026-03-31"} {
		before := map[string]string{"2026-01": "2025-12-31", "2026-02": "2026-01-31", "2026-03": "2026-02-28"}[month]
		var income, expenses int64
		for _, f := range flows {
			if strings.HasPrefix(f.date, month) && f.kind == "income" {
				income += francs(f.minor, f.currency, f.date)
			} else if strings.HasPrefix(f.date, month) && f.kind == "expense" {
				expenses -= francs(f.minor, f.currency, f.date)
			}
		}
		m := b.month(t, month)
		difference := worth(last) - worth(before) - income + expenses
		if m.Income.Minor() != income || m.Expenses.Minor() != expenses || m.Net.Minor() != income-expenses ||
			len(m.Unconverted) != 0 || m.Difference == nil || m.Difference.Minor() != difference {
			t.Errorf("%s: %+v, difference %v; want %d %d %d", month, m, m.Difference, income, expenses, difference)
		}
		if w := b.worth(t, last); w.Total.Minor() != worth(last) {
			t.Errorf("%s: %+v, want %d", last, w, worth(last))
		}
	}

}

func TestWorthHistory(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	franc, euro, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "EUR"), b.account(t, ledger.Expense, "")
	history := func(today string) (out []string) {
		t.Helper()
		points, err := b.WorthHistory(t.Context(), b.scope, ledger.Date(today), 4)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range points {
			out = append(out, fmt.Sprint(p.Date, " ", p.Total.Decimal(), " ", p.Complete))
			if w := b.worth(t, string(p.Date)); w.Total != p.Total || (len(w.Unconverted) == 0) != p.Complete {
				t.Errorf("%s differs from the worth on that day: %v", p.Date, w)
			}
		}
		return out
	}
	if got := history("2026-03-31"); len(got) != 0 {
		t.Errorf("without money: %q", got)
	}
	// Money recorded and deleted again does not start the history.
	gone := b.record(t, spend(franc, "2025-12-01", food, "5"))
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), gone.ID, gone.Version); err != nil {
		t.Fatal(err)
	}
	b.record(t, opening(franc, "2026-01-31", "100"))
	b.record(t, spend(franc, "2026-02-28", food, "10.05"))
	b.record(t, opening(euro, "2026-03-01", "50"))
	b.record(t, spend(franc, "2026-04-01", food, "1")) // after today
	// The month has 31 days; the one before has no 31st.
	if got, want := history("2026-03-31"), []string{"2026-01-31 100.00 true", "2026-02-28 89.95 true", "2026-03-31 89.95 false"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	b.rate(t, "2026-03-15", "EUR", "0.90", "CHF")
	if got, want := history("2026-03-31"), []string{"2026-01-31 100.00 true", "2026-02-28 89.95 true", "2026-03-31 134.95 true"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := history("2026-01-05"), []string(nil); !slices.Equal(got, want) {
		t.Errorf("before the first money: %q", got)
	}
	if got := history("2026-12-18"); len(got) != 4 || got[0] != "2026-09-30 133.95 true" || got[3] != "2026-12-18 133.95 true" {
		t.Errorf("at the end of a year: %q", got)
	}
}
