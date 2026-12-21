package sqlite

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

func atoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func decimals(amounts []money.Amount) (out []string) {
	for _, a := range amounts {
		out = append(out, a.Decimal())
	}
	return out
}

// TestTrend reads two years, each month beside the one a year before, and
// agrees with the monthly reports.
func TestTrend(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, euro := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Asset, "EUR")
	food := p.category(t, ledger.Expense, "Food T", "")
	out := p.category(t, ledger.Expense, "Restaurants T", food)
	rent := p.category(t, ledger.Expense, "Rent T", "")
	wages := p.category(t, ledger.Income, "Wages T", "")
	for _, in := range []ledger.Input{
		spend(giro, "2094-05-03", food, "11"), // only a year before the first month that is shown
		spend(giro, "2095-03-03", food, "80"),
		spend(giro, "2096-03-03", food, "100"),
		spend(giro, "2096-03-20", out, "30"),
		spend(giro, "2096-07-01", rent, "1000"),
		{Kind: ledger.Earning, Date: "2096-07-25", AccountID: giro, Parts: []ledger.InputPart{{CategoryID: wages, Amount: "5000"}}},
		spend(giro, "2097-03-02", food, "50"),
		spend(euro, "2096-09-09", food, "20"), // no rate
	} {
		p.record(t, in)
	}
	s, today := p.forecasts(), ledger.Date("2097-03-15")
	trend := func(scope space.Scope, category string) forecast.Trend {
		t.Helper()
		got, err := s.Trend(t.Context(), scope, category, today)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	f := trend(p.scope, food)
	if len(f.Months) != 24 || f.Months[0] != "2095-04" || f.Months[23] != "2097-03" || len(f.Lines) != 1 || f.Lines[0].Key != food {
		t.Fatalf("%+v", f)
	}
	at := func(month string) int { return slices.Index(f.Months, month) }
	line := f.Lines[0]
	for month, want := range map[string][2]string{"2096-03": {"130.00", "80.00"}, "2097-03": {"50.00", "130.00"}, "2095-05": {"0.00", "11.00"}} {
		if got := [2]string{line.Amounts[at(month)].Decimal(), line.YearBefore[at(month)].Decimal()}; got != want {
			t.Error(month, got, want)
		}
	}
	if line.Year.Decimal() != "130.00" || line.Before.Decimal() != "80.00" {
		t.Error("years", line.Year, line.Before)
	}
	if !slices.Equal(f.Unconverted, []string{"2096-09"}) {
		t.Error("unconverted", f.Unconverted)
	}
	if r := trend(p.scope, out); r.Lines[0].Amounts[at("2096-03")].Decimal() != "30.00" || r.Lines[0].Year.Decimal() != "30.00" {
		t.Error("a subcategory alone", decimals(r.Lines[0].Amounts))
	}

	// Every amount is that of the monthly report.
	all := trend(p.scope, "")
	if keys := []string{all.Lines[0].Key, all.Lines[1].Key, all.Lines[2].Key}; !slices.Equal(keys, []string{"income", "expenses", "left"}) {
		t.Fatal(keys)
	}
	report := func(month string) (ledger.Month, int64) {
		m, err := p.Month(t.Context(), p.scope, month)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, part := range m.Categories {
			if part.CategoryID == food || part.CategoryID == out {
				sum += part.Amount.Minor()
			}
		}
		return m, sum
	}
	for i, month := range f.Months {
		m, sum := report(month)
		if line.Amounts[i].Minor() != sum {
			t.Error("category", month, line.Amounts[i], sum)
		}
		if _, sum := report(strconv.Itoa(atoi(t, month[:4])-1) + month[4:]); line.YearBefore[i].Minor() != sum {
			t.Error("year before", month, line.YearBefore[i], sum)
		}
		for k, want := range []money.Amount{m.Income, m.Expenses, m.Net} {
			if all.Lines[k].Amounts[i] != want {
				t.Error(all.Lines[k].Key, month, all.Lines[k].Amounts[i], want)
			}
		}
	}
	if all.Lines[0].Year.Decimal() != "5000.00" || all.Lines[1].Year.Decimal() != "1130.00" || all.Lines[2].Year.Decimal() != "3870.00" {
		t.Error("totals", all.Lines[0].Year, all.Lines[1].Year, all.Lines[2].Year)
	}

	// Only income and expense categories of the space.
	other := newPlanner(t)
	for name, category := range map[string]string{"an account": giro, "unknown": "nothing", "another space": other.category(t, ledger.Expense, "X", "")} {
		if _, err := s.Trend(t.Context(), p.scope, category, today); !errors.Is(err, ledger.ErrAccount) {
			t.Error(name, err)
		}
	}
	if _, err := s.Trend(t.Context(), p.scope, food, "2097-3-1"); err == nil {
		t.Error("a wrong day")
	}
	if got := trend(p.as(t, space.Viewer), food); !reflect.DeepEqual(got, f) {
		t.Error("a viewer sees another trend")
	}
}

// keptByHand is how a program wrote a kept forecast in the first format. Later
// programs must read it as it is.
const keptByHand = `{"format":1,"method":1,"program":"0.4.0","today":"2097-03-15","first_month":"2097-01","complete":[],
"currency":"CHF","scale":2,"accounts":["%s"],
"months":[{"month":"2097-01","open":false,"missing":[],"budgeted":true},{"month":"2097-02","open":false,"missing":[],"budgeted":true},
{"month":"2097-03","open":true,"missing":[],"budgeted":true},{"month":"2097-04","open":true,"missing":[],"budgeted":true},
{"month":"2097-05","open":true,"missing":[],"budgeted":true},{"month":"2097-06","open":true,"missing":[],"budgeted":true},
{"month":"2097-07","open":true,"missing":[],"budgeted":true},{"month":"2097-08","open":true,"missing":[],"budgeted":true},
{"month":"2097-09","open":true,"missing":[],"budgeted":true},{"month":"2097-10","open":true,"missing":[],"budgeted":true},
{"month":"2097-11","open":true,"missing":[],"budgeted":true},{"month":"2097-12","open":true,"missing":[],"budgeted":true}],
"rows":[{"category_id":"%s","happened":["1","2","3","0","0","0","0","0","0","0","0","0"],
"planned":["1","2","3.5","1000.25","1000","1000","1000","1000","1000","1000","1000","1000"]}],
"totals":{"income":{"happened":["0","0","0","0","0","0","0","0","0","0","0","0"]},
"expenses":{"happened":["1","2","3","0","0","0","0","0","0","0","0","0"],"planned":["1","2","3.5","1000.25","1000","1000","1000","1000","1000","1000","1000","1000"]},
"sent":{"happened":["0","0","0","0","0","0","0","0","0","0","0","0"]},"received":{"happened":["0","0","0","0","0","0","0","0","0","0","0","0"]},
"left":{"happened":["-1","-2","-3","0","0","0","0","0","0","0","0","0"]}},"missing":[]}`

// TestKeptForecast keeps a forecast as it was, and compares it with the months
// that are over since.
func TestKeptForecast(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro := p.account(t, ledger.Asset, "CHF")
	food := p.category(t, ledger.Expense, "Food K", "")
	gifts := p.category(t, ledger.Expense, "Gifts K", "")
	p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2096-12-31", AccountID: giro, Amount: "10000"})
	for _, day := range []string{"2097-01-05", "2097-02-05", "2097-03-02"} {
		p.record(t, spend(giro, day, food, "120"))
	}
	year := []string{"400", "400", "400", "400", "400", "400", "400", "400", "400", "400", "400", "400"}
	budgetBefore := p.adopt(t, p.save(t, p.start(t, "2097-01", ""), budget.LineInput{CategoryID: food, Amounts: year}))
	s, kept := p.forecasts(), ledger.Date("2097-03-15")
	settings := forecast.Settings{Today: kept, First: "2097-01"}
	then := p.forecast(t, settings)

	before := p.dump(t)
	op := uuid.New().String()
	id, err := s.Keep(t.Context(), p.scope, op, " March ", settings)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.Keep(t.Context(), p.scope, op, " March ", settings); err != nil || again != id {
		t.Error("the same operation keeps twice:", again, err)
	}
	if p.dump(t) != before {
		t.Error("keeping changed the ledger or a budget")
	}
	list, err := s.KeptForecasts(t.Context(), p.scope)
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].Note != "March" || list[0].KeptBy != "anna" || list[0].Program == "" {
		t.Fatalf("%+v %v", list, err)
	}
	k := list[0]
	if k.Forecast.Settings.Today != kept || k.Forecast.Currency != "CHF" || !slices.Equal(k.Accounts, []string{giro}) || len(k.Forecast.Rows) != len(then.Rows) {
		t.Fatalf("%+v", k)
	}
	for i, r := range then.Rows {
		if got := k.Forecast.Rows[i]; got.CategoryID != r.CategoryID || !reflect.DeepEqual(rowText(got), rowText(r)) {
			t.Errorf("row %d %v, calculated %v", i, rowText(got), rowText(r))
		}
	}
	if !reflect.DeepEqual(rowText(k.Forecast.Totals.Left), rowText(then.Totals.Left)) || len(k.Forecast.Months) != len(then.Months) {
		t.Error("totals differ")
	}
	for i, m := range then.Months {
		if got := k.Forecast.Months[i]; got.Month != m.Month || got.Open != m.Open || got.Budgeted != m.Budgeted || !slices.Equal(got.Missing, m.Missing) {
			t.Errorf("month %+v, calculated %+v", got, m)
		}
	}
	content := func() string {
		one, err := p.s.KeptForecast(t.Context(), p.scope, id)
		if err != nil {
			t.Fatal(err)
		}
		return string(one.Content)
	}
	written := content()

	// What happened since; also a late payment in a month that was over, a
	// new category and a new revision of the budget.
	for _, in := range []ledger.Input{
		spend(giro, "2097-02-27", food, "25"),
		spend(giro, "2097-04-10", food, "500"),
		spend(giro, "2097-04-20", gifts, "70"),
		spend(giro, "2097-05-10", food, "350"),
		spend(giro, "2097-06-01", food, "5"),
	} {
		p.record(t, in)
	}
	p.adopt(t, p.save(t, p.start(t, "2097-01", budgetBefore.ID), budget.LineInput{CategoryID: food, Amounts: []string{"9", "9", "9", "9", "9", "9", "9", "9", "9", "9", "9", "9"}}))
	if content() != written {
		t.Error("a kept forecast changed with the transactions")
	}

	c, err := s.CheckKept(t.Context(), p.scope, id, "2097-06-03", nil)
	if err != nil {
		t.Fatal(err)
	}
	var compared []string
	for _, m := range c.Months {
		if m.Compared {
			compared = append(compared, m.Month)
		}
	}
	if !slices.Equal(compared, []string{"2097-03", "2097-04", "2097-05"}) || !c.Months[4].Over || c.Months[5].Over {
		t.Fatalf("compared %v", c.Months)
	}
	if len(c.Rows) != 2 || c.Rows[0].CategoryID != food || c.Rows[1].CategoryID != gifts {
		t.Fatalf("%+v", c.Rows)
	}
	f, g := c.Rows[0], c.Rows[1]
	if f.Sums.Planned == nil || f.Sums.Planned.Decimal() != "1200.00" || f.Sums.Happened.Decimal() != "970.00" {
		t.Errorf("food %v %v", f.Sums.Planned, f.Sums.Happened)
	}
	if f.Now[1].Decimal() != "145.00" || f.Happened[1].Decimal() != "120.00" || f.Now[5].Decimal() != "5.00" || f.Now[6].Decimal() != "0.00" {
		t.Errorf("food now %v, then %v", yearText(&f.Now), yearText(&f.Happened))
	}
	if g.Planned != nil || g.Sums.Planned != nil || g.Sums.Happened.Decimal() != "70.00" {
		t.Errorf("gifts %+v", g.Sums)
	}
	if c.Totals.Expenses.Sums.Happened.Decimal() != "1040.00" || c.Totals.Left.Sums.Happened.Decimal() != "-1040.00" ||
		c.Totals.Expenses.Sums.Planned.Decimal() != "1200.00" {
		t.Errorf("totals %+v", c.Totals.Expenses.Sums)
	}
	for i, month := range []string{"2097-01", "2097-02", "2097-03", "2097-04", "2097-05", "2097-06"} {
		m, err := p.Month(t.Context(), p.scope, month)
		if err != nil {
			t.Fatal(err)
		}
		if c.Totals.Expenses.Now[i] != m.Expenses || c.Totals.Income.Now[i] != m.Income {
			t.Error("not the monthly report", month)
		}
	}

	// A month without complete records is not compared, unless somebody says
	// that nothing is missing.
	if c, err = s.CheckKept(t.Context(), p.scope, id, "2097-08-02", nil); err != nil || c.Months[6].Compared || !slices.Equal(c.Months[6].Missing, []string{giro}) {
		t.Errorf("july %+v %v", c.Months[6], err)
	}
	if c, err = s.CheckKept(t.Context(), p.scope, id, "2097-08-02", []string{"2097-07"}); err != nil || !c.Months[6].Compared {
		t.Errorf("july complete %+v %v", c.Months[6], err)
	}
	if _, err := s.CheckKept(t.Context(), p.scope, id, "2097-08-02", []string{"2097-08"}); !errors.Is(err, forecast.ErrSettings) {
		t.Error("a month that is not over:", err)
	}

	// A kept forecast in the first format, as an older program wrote it.
	old := strings.Replace(strings.Replace(keptByHand, "%s", giro, 1), "%s", food, 1)
	byHand, err := p.s.KeepForecast(t.Context(), p.scope, ledger.Operation{ID: uuid.New().String()}, forecast.Stored{ID: uuid.NewV7().String(), Content: []byte(old)})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = s.CheckKept(t.Context(), p.scope, byHand, "2097-06-03", nil); err != nil {
		t.Fatal(err)
	}
	if c.Kept.Program != "0.4.0" || c.Rows[0].Sums.Planned.Decimal() != "2003.75" || c.Rows[0].Planned[3].Decimal() != "1000.25" || c.Rows[0].Usual != nil {
		t.Errorf("by hand %+v", c.Rows[0])
	}

	// Who may do what.
	if _, err := s.Keep(t.Context(), p.scope, uuid.New().String(), strings.Repeat("x", 201), settings); !errors.Is(err, forecast.ErrKeptInvalid) {
		t.Error("a long note:", err)
	}
	other := newPlanner(t)
	if _, err := other.forecasts().CheckKept(t.Context(), other.scope, id, "2097-06-03", nil); !errors.Is(err, forecast.ErrKeptNotFound) {
		t.Error("another space:", err)
	}
	if err := other.forecasts().Forget(t.Context(), other.scope, id); !errors.Is(err, forecast.ErrKeptNotFound) {
		t.Error("another space forgets:", err)
	}
	viewer := p.as(t, space.Viewer)
	if _, err := s.CheckKept(t.Context(), viewer, id, "2097-06-03", nil); err != nil {
		t.Error("a viewer compares:", err)
	}
	if _, err := s.Keep(t.Context(), viewer, uuid.New().String(), "", settings); !errors.Is(err, space.ErrForbidden) {
		t.Error("a viewer keeps:", err)
	}
	reviewer := p.as(t, space.Reviewer)
	if err := s.Forget(t.Context(), reviewer, id); !errors.Is(err, space.ErrForbidden) {
		t.Error("a reviewer forgets:", err)
	}
	owner := p.as(t, space.Owner)
	if err := s.Forget(t.Context(), owner, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(t.Context(), owner, id); !errors.Is(err, forecast.ErrKeptNotFound) {
		t.Error("twice:", err)
	}
	if list, err := s.KeptForecasts(t.Context(), owner); err != nil || len(list) != 1 || list[0].ID != byHand {
		t.Error("left", list, err)
	}

	// At most one each month for ten years.
	for range forecast.MostKept - 1 {
		if _, err := p.s.KeepForecast(t.Context(), owner, ledger.Operation{ID: uuid.New().String()}, forecast.Stored{ID: uuid.NewV7().String(), Content: []byte(old)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Keep(t.Context(), owner, uuid.New().String(), "", forecast.Settings{Today: "2097-06-03", First: "2097-01"}); !errors.Is(err, forecast.ErrKeptFull) {
		t.Error("too many:", err)
	}
	var audited int
	if err := p.s.db.QueryRow("SELECT count(*) FROM audit_event WHERE action LIKE 'forecast.%'").Scan(&audited); err != nil || audited != 2+forecast.MostKept {
		t.Error("audited", audited, err)
	}
}
