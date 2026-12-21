package sqlite

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
)

// An invented family pays and earns for three years. The first two are its
// history, the third is the one that is forecast.
type family struct {
	name   string
	season []string // categories whose budget follows the last two years
	// limit is the largest miss of the expenses that is accepted, in percent
	// of the year: what the program reached when this was written, with room.
	limit float64
	pay   func(r *rand.Rand, year, month int, add func(day int, category string, cents float64))
}

// invoice is one transaction of a family, in cents.
type invoice struct {
	date     string
	category string
	cents    int64
}

// The categories of every family; income first.
var (
	incomeNames  = []string{"wages", "invoices"}
	expenseNames = []string{"rent", "insurance", "groceries", "leisure", "phone", "fees", "heating", "holidays", "gifts", "taxes", "repairs"}
)

// varied is about amount, differing by the share spread in either direction.
func varied(r *rand.Rand, amount, spread float64) float64 {
	return amount * max(0.05, 1+spread*r.NormFloat64())
}

// basics are what an employed person pays every month.
func basics(r *rand.Rand, add func(int, string, float64), rent, groceries float64) {
	add(1, "rent", rent)
	add(5, "insurance", 42000)
	for week := range 4 {
		add(3+7*week, "groceries", varied(r, groceries, 0.2))
	}
	for _, day := range []int{9, 21} {
		add(day, "leisure", varied(r, 8000, 0.5))
	}
	add(15, "phone", varied(r, 6500, 0.05))
}

var families = []family{
	{name: "steady", limit: 3, pay: func(r *rand.Rand, year, month int, add func(int, string, float64)) {
		add(25, "wages", 650000)
		basics(r, add, 190000, 13000)
	}},
	{name: "seasonal", limit: 4, season: []string{"wages", "heating", "holidays", "gifts"},
		pay: func(r *rand.Rand, year, month int, add func(int, string, float64)) {
			add(25, "wages", 600000)
			if month == 12 { // a thirteenth salary
				add(20, "wages", 600000)
				add(10, "gifts", varied(r, 120000, 0.2))
			}
			if month <= 3 || month >= 10 {
				add(12, "heating", varied(r, []float64{40000, 35000, 25000, 0, 0, 0, 0, 0, 0, 15000, 30000, 40000}[month-1], 0.15))
			}
			if month == 7 {
				add(8, "holidays", varied(r, 300000, 0.2))
			}
			basics(r, add, 190000, 13000)
		}},
	{name: "rising", limit: 9, pay: func(r *rand.Rand, year, month int, add func(int, string, float64)) {
		add(25, "wages", 650000)
		rent, groceries := 190000.0, 13000.0
		if year == 2096 && month >= 4 { // a new flat, and prices go up
			rent, groceries = 215000, 14500
		}
		basics(r, add, rent, groceries)
	}},
	{name: "self-employed", limit: 5, pay: func(r *rand.Rand, year, month int, add func(int, string, float64)) {
		for i := range r.IntN(4) {
			add(6+7*i, "invoices", varied(r, 300000, 0.4))
		}
		if month%3 == 0 {
			add(28, "taxes", 150000)
		}
		basics(r, add, 170000, 13000)
	}},
	{name: "one-offs", limit: 9, pay: func(r *rand.Rand, year, month int, add func(int, string, float64)) {
		add(25, "wages", 650000)
		basics(r, add, 190000, 13000)
		if (year == 2094 && month == 9) || (year == 2095 && month == 5) || (year == 2096 && month == 6) {
			add(14, "repairs", varied(r, 300000, 0.3))
		}
	}},
}

// payments of the three years, by date.
func (h family) payments(seed uint64) (out []invoice) {
	r := rand.New(rand.NewPCG(seed, 2096))
	for year := 2094; year <= 2096; year++ {
		for month := 1; month <= 12; month++ {
			add := func(day int, category string, cents float64) {
				if rounded := int64(math.Round(cents/5)) * 5; rounded > 0 {
					out = append(out, invoice{fmt.Sprintf("%d-%02d-%02d", year, month, day), category, rounded})
				}
			}
			h.pay(r, year, month, add)
			// The bank's fee on the last day shows that the month is recorded.
			add(lastDay(year, month), "fees", 500)
		}
	}
	slices.SortStableFunc(out, func(a, b invoice) int { return strings.Compare(a.date, b.date) })
	return out
}

// lastDay is the last day of a month.
func lastDay(year, month int) int {
	return [12]int{31, 28 + boolInt(year%4 == 0), 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func centsText(c int64) string { return fmt.Sprintf("%d.%02d", c/100, c%100) }

func centsOf(t *testing.T, a *money.Amount) int64 {
	t.Helper()
	if a == nil {
		t.Fatal("no estimate")
	}
	if a.Scale() != 2 {
		t.Fatal("scale", a.Scale())
	}
	return a.Minor()
}

// The days on which forecasts are kept: after one, four, eight and ten months.
var keptOn = []ledger.Date{"2096-02-01", "2096-05-01", "2096-09-01", "2096-11-01"}

// miss is how far a kept forecast was from what happened, in cents.
type miss struct {
	household   string
	seed        uint64
	day         ledger.Date
	months      int
	happened    [2]int64 // income, expenses
	year        [2]int64 // what happened in the whole year
	planned     [2]int64
	usual       [2]int64
	plannedLeft int64 // estimate less what happened
	usualLeft   int64
}

// measureHousehold lives through the year of a family, keeps forecasts on
// the days and compares them with what happened.
func measureHousehold(t *testing.T, h family, seed uint64) []miss {
	p := newPlanner(t)
	giro := p.account(t, ledger.Asset, "CHF")
	ids := map[string]string{}
	for _, name := range incomeNames {
		ids[name] = p.category(t, ledger.Income, name, "")
	}
	for _, name := range expenseNames {
		ids[name] = p.category(t, ledger.Expense, name, "")
	}
	all, recorded := h.payments(seed), 0
	until := func(day ledger.Date) {
		for ; recorded < len(all) && ledger.Date(all[recorded].date) < day; recorded++ {
			pay := all[recorded]
			kind := ledger.Spending
			if slices.Contains(incomeNames, pay.category) {
				kind = ledger.Earning
			}
			p.record(t, ledger.Input{Kind: kind, Date: ledger.Date(pay.date), AccountID: giro,
				Parts: []ledger.InputPart{{CategoryID: ids[pay.category], Amount: centsText(pay.cents)}}})
		}
	}

	// At the turn of the year, the person adopts the proposal as it is.
	until("2096-01-01")
	settings := budget.Settings{Today: "2096-01-01", First: "2096-01", Season: []string{}}
	for _, name := range h.season {
		settings.Season = append(settings.Season, ids[name])
	}
	proposal, err := p.Propose(t.Context(), p.scope, settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(proposal.Settings.Months) != 24 {
		t.Fatal("months", proposal.Settings.Months)
	}
	fingerprint, err := proposal.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.StartProposed(t.Context(), p.scope, uuid.New().String(), settings, fingerprint, budget.Version{})
	if err != nil {
		t.Fatal(err)
	}
	p.adopt(t, draft)

	s, kept := p.forecasts(), []string{}
	for _, day := range keptOn {
		until(day)
		id, err := s.Keep(t.Context(), p.scope, uuid.New().String(), string(day), forecast.Settings{Today: day, First: "2096-01"})
		if err != nil {
			t.Fatal(err)
		}
		kept = append(kept, id)
	}
	until("2097-01-01")

	var out []miss
	for i, id := range kept {
		c, err := s.CheckKept(t.Context(), p.scope, id, "2097-01-15", nil)
		if err != nil {
			t.Fatal(err)
		}
		m := miss{household: h.name, seed: seed, day: keptOn[i]}
		var compared []string
		for _, month := range c.Months {
			if month.Compared {
				compared = append(compared, month.Month)
			}
		}
		// Every month from the day on, and no other.
		if m.months = len(compared); m.months == 0 || compared[0] != string(keptOn[i][:7]) || compared[len(compared)-1] != "2096-12" {
			t.Fatal(keptOn[i], compared)
		}
		// What happened agrees with the invented payments.
		var want [2]int64
		for _, pay := range all {
			kind := boolInt(!slices.Contains(incomeNames, pay.category))
			if slices.Contains(compared, pay.date[:7]) {
				want[kind] += pay.cents
			}
			if pay.date[:4] == "2096" {
				m.year[kind] += pay.cents
			}
		}
		for j, sums := range []forecast.Sums{c.Totals.Income.Sums, c.Totals.Expenses.Sums} {
			m.happened[j] = sums.Happened.Minor()
			m.planned[j], m.usual[j] = centsOf(t, sums.Planned), centsOf(t, sums.Usual)
		}
		if m.happened != want {
			t.Fatal(keptOn[i], m.happened, want)
		}
		m.plannedLeft = (m.planned[0] - m.planned[1]) - (m.happened[0] - m.happened[1])
		m.usualLeft = (m.usual[0] - m.usual[1]) - (m.happened[0] - m.happened[1])
		out = append(out, m)
	}
	return out
}

// accuracySeeds is how many times each family lives through its year.
const accuracySeeds = 8

// TestAccuracy measures how far kept forecasts were from the year that
// followed, in invented families. The limits are those that the program
// reached when it was measured first, with a little room, so that a change
// that makes forecasts worse is noticed.
func TestAccuracy(t *testing.T) {
	t.Parallel()
	results := make([][]miss, len(families)*accuracySeeds)
	t.Run("families", func(t *testing.T) {
		for i := range results {
			h, seed := families[i/accuracySeeds], uint64(i%accuracySeeds+1)
			t.Run(fmt.Sprintf("%s/%d", h.name, seed), func(t *testing.T) {
				t.Parallel()
				results[i] = measureHousehold(t, h, seed)
			})
		}
	})
	if t.Failed() {
		return
	}

	// The middle and the largest miss of the seeds. A miss is in percent of
	// what happened in the whole year, because the forecast says how the year
	// will end; what is left is in francs.
	type key struct {
		household string
		day       ledger.Date
	}
	grouped := map[key][]miss{}
	for _, r := range results {
		for _, m := range r {
			k := key{m.household, m.day}
			grouped[k] = append(grouped[k], m)
		}
	}
	percent := func(estimate, happened, year int64) float64 {
		return 100 * math.Abs(float64(estimate-happened)) / float64(year)
	}
	spread := func(ms []miss, of func(miss) float64) (middle, worst float64) {
		values := make([]float64, len(ms))
		for i, m := range ms {
			values[i] = of(m)
		}
		slices.Sort(values)
		return values[len(values)/2], values[len(values)-1]
	}
	report := []string{"| Household | Kept on | Months | Expenses as planned | Expenses as so far | Income as planned | Income as so far | Left as planned (CHF) | Left as so far (CHF) |",
		"| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"}
	keys := slices.SortedFunc(func(yield func(key) bool) {
		for k := range grouped {
			if !yield(k) {
				return
			}
		}
	}, func(a, b key) int {
		return cmp.Or(slices.IndexFunc(families, func(h family) bool { return h.name == a.household })-
			slices.IndexFunc(families, func(h family) bool { return h.name == b.household }), strings.Compare(string(a.day), string(b.day)))
	})
	for _, k := range keys {
		ms := grouped[k]
		cells := []string{k.household, string(k.day), strconv.Itoa(ms[0].months)}
		for _, of := range []func(miss) float64{
			func(m miss) float64 { return percent(m.planned[1], m.happened[1], m.year[1]) },
			func(m miss) float64 { return percent(m.usual[1], m.happened[1], m.year[1]) },
			func(m miss) float64 { return percent(m.planned[0], m.happened[0], m.year[0]) },
			func(m miss) float64 { return percent(m.usual[0], m.happened[0], m.year[0]) },
		} {
			middle, worst := spread(ms, of)
			cells = append(cells, fmt.Sprintf("%.1f %% (%.1f %%)", middle, worst))
		}
		for _, of := range []func(miss) float64{
			func(m miss) float64 { return math.Abs(float64(m.plannedLeft)) / 100 },
			func(m miss) float64 { return math.Abs(float64(m.usualLeft)) / 100 },
		} {
			middle, worst := spread(ms, of)
			cells = append(cells, fmt.Sprintf("%.0f (%.0f)", middle, worst))
		}
		report = append(report, "| "+strings.Join(cells, " | ")+" |")
		at := slices.IndexFunc(families, func(h family) bool { return h.name == k.household })
		for _, of := range []func(miss) float64{
			func(m miss) float64 { return percent(m.planned[1], m.happened[1], m.year[1]) },
			func(m miss) float64 { return percent(m.usual[1], m.happened[1], m.year[1]) },
		} {
			if _, worst := spread(ms, of); worst > families[at].limit {
				t.Errorf("%s on %s: expenses missed by %.1f %% of the year", k.household, k.day, worst)
			}
		}
	}
	t.Log("\n" + strings.Join(report, "\n"))
	if path := os.Getenv("ACCURACY_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(strings.Join(report, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
