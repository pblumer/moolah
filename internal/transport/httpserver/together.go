package httpserver

import (
	"net/http"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/together"
)

// The two routes below are for the person who asks alone. What they choose is
// not visible in any space.

type togetherPart struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Kind        space.Kind     `json:"kind"`
	Worth       string         `json:"worth"`
	WorthOpen   []moneyView    `json:"worth_unconverted"`
	Month       sumsView       `json:"month"`
	MonthOpen   []sumsView     `json:"month_unconverted"`
	WorthRates  []usedRateView `json:"worth_rates"`
	ReportRates []usedRateView `json:"month_rates"`
}

type sumsView struct {
	Currency string `json:"currency"`
	Income   string `json:"income"`
	Expenses string `json:"expenses"`
	Net      string `json:"net"`
	Sent     string `json:"sent"`
	Received string `json:"received"`
}

func viewSums(t ledger.Totals) sumsView {
	return sumsView{t.Currency, t.Income.Decimal(), t.Expenses.Decimal(), t.Net.Decimal(), t.Sent.Decimal(), t.Received.Decimal()}
}

type excludedSpace struct {
	ID   string     `json:"id"`
	Name string     `json:"name"`
	Kind space.Kind `json:"kind"`
}

func (a *api) getTogether(w http.ResponseWriter, r *http.Request, c caller) {
	day, err := today(c)
	if err != nil {
		a.fail(w, err)
		return
	}
	report, err := c.together.Report(r.Context(), c.person.ID, r.PathValue("month"), day)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Date     ledger.Date     `json:"date"`
		Currency string          `json:"currency"`
		Worth    string          `json:"worth"`
		Month    sumsView        `json:"month"`
		Complete bool            `json:"complete"`
		Spaces   []togetherPart  `json:"spaces"`
		Excluded []excludedSpace `json:"excluded"`
	}{report.Date, report.Currency, report.Worth.Decimal(), viewSums(report.Month), report.Complete, []togetherPart{}, []excludedSpace{}}
	for _, p := range report.Parts {
		one := togetherPart{p.Space.ID, p.Space.Name, p.Space.Kind, p.Worth.Total.Decimal(), []moneyView{},
			viewSums(p.Month.Totals), []sumsView{}, viewUsedRates(p.Worth.Rates), viewUsedRates(p.Month.Rates)}
		for _, amount := range p.Worth.Unconverted {
			one.WorthOpen = append(one.WorthOpen, *viewMoney(amount))
		}
		for _, t := range p.Month.Unconverted {
			one.MonthOpen = append(one.MonthOpen, viewSums(t))
		}
		out.Spaces = append(out.Spaces, one)
	}
	for _, s := range report.Excluded {
		out.Excluded = append(out.Excluded, excludedSpace{s.ID, s.Name, s.Kind})
	}
	reply(w, http.StatusOK, out)
}

func (a *api) saveTogether(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Currency string   `json:"currency"`
		Spaces   []string `json:"spaces"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.noContent(w, c.together.Save(r.Context(), c.person.ID, together.Choice{Currency: in.Currency, Spaces: in.Spaces}))
}
