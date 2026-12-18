package httpserver

import (
	"net/http"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

type rateView struct {
	ID     string      `json:"id"`
	Date   ledger.Date `json:"date"`
	Base   string      `json:"base"`
	Quote  string      `json:"quote"`
	Value  string      `json:"value"` // one unit of base in quote
	Source string      `json:"source"`
}

type usedRateView struct {
	rateView
	Outdated bool `json:"outdated"`
}

func viewRate(r ledger.Rate) rateView {
	return rateView{r.ID, r.Date, r.Value.Base(), r.Value.Quote(), r.Value.Decimal(), r.Source}
}

func viewUsedRates(rates []ledger.UsedRate) []usedRateView {
	out := []usedRateView{}
	for _, r := range rates {
		out = append(out, usedRateView{viewRate(r.Rate), r.Outdated})
	}
	return out
}

type totalsView struct {
	Currency   string     `json:"currency"`
	Income     string     `json:"income"`
	Expenses   string     `json:"expenses"`
	Net        string     `json:"net"`
	Sent       string     `json:"sent"`     // to other spaces
	Received   string     `json:"received"` // from other spaces
	Categories []partView `json:"categories"`
}

func viewTotals(t ledger.Totals) totalsView {
	return totalsView{t.Currency, t.Income.Decimal(), t.Expenses.Decimal(), t.Net.Decimal(),
		t.Sent.Decimal(), t.Received.Decimal(), viewParts(t.Categories)}
}

func (a *api) getMonth(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	month, err := c.ledger.Month(r.Context(), scope, r.PathValue("month"))
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		totalsView
		Unconverted []totalsView   `json:"unconverted"`
		Foreign     bool           `json:"foreign"`
		Difference  string         `json:"difference,omitempty"` // from changed rates, if known
		Rates       []usedRateView `json:"rates"`
	}{viewTotals(month.Totals), []totalsView{}, month.Foreign, "", viewUsedRates(month.Rates)}
	for _, t := range month.Unconverted {
		out.Unconverted = append(out.Unconverted, viewTotals(t))
	}
	if month.Difference != nil {
		out.Difference = month.Difference.Decimal()
	}
	reply(w, http.StatusOK, out)
}

// getWorth values all accounts as of today.
func (a *api) getWorth(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	day, err := today(c)
	if err != nil {
		a.fail(w, err)
		return
	}
	worth, err := c.ledger.Worth(r.Context(), scope, day)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Date        ledger.Date       `json:"date"`
		Currency    string            `json:"currency"`
		Total       string            `json:"total"`
		Accounts    map[string]string `json:"accounts"` // converted amounts by ID
		Unconverted []moneyView       `json:"unconverted"`
		Rates       []usedRateView    `json:"rates"`
	}{worth.Date, worth.Total.Currency(), worth.Total.Decimal(), map[string]string{}, []moneyView{}, viewUsedRates(worth.Rates)}
	for id, amount := range worth.Accounts {
		out.Accounts[id] = amount.Decimal()
	}
	for _, amount := range worth.Unconverted {
		out.Unconverted = append(out.Unconverted, *viewMoney(amount))
	}
	reply(w, http.StatusOK, out)
}

// historyMonths is how many months the overview shows.
const historyMonths = 6

func (a *api) getWorthHistory(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	day, err := today(c)
	if err != nil {
		a.fail(w, err)
		return
	}
	history, err := c.ledger.WorthHistory(r.Context(), scope, day, historyMonths)
	if err != nil {
		a.fail(w, err)
		return
	}
	type view struct {
		Date     ledger.Date `json:"date"`
		Currency string      `json:"currency"`
		Total    string      `json:"total"`
		Complete bool        `json:"complete"`
	}
	out := []view{}
	for _, at := range history {
		out = append(out, view{at.Date, at.Total.Currency(), at.Total.Decimal(), at.Complete})
	}
	reply(w, http.StatusOK, out)
}

func (a *api) listRates(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	rates, err := c.ledger.Rates(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []rateView{}
	for _, one := range rates {
		out = append(out, viewRate(one))
	}
	reply(w, http.StatusOK, out)
}

func (a *api) replyRate(w http.ResponseWriter, status int, rate ledger.Rate, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, status, viewRate(rate))
}

func (a *api) addRate(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string      `json:"operation"`
		Date      ledger.Date `json:"date"`
		Base      string      `json:"base"`
		Quote     string      `json:"quote"`
		Value     string      `json:"value"`
		Source    string      `json:"source"`
	}
	if !a.read(w, r, &in) {
		return
	}
	rate, err := c.ledger.AddRate(r.Context(), scope, in.Operation, in.Date, in.Base, in.Quote, in.Value, in.Source)
	a.replyRate(w, http.StatusCreated, rate, err)
}

func (a *api) correctRate(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Value     string `json:"value"`
		Source    string `json:"source"`
	}
	if !a.read(w, r, &in) {
		return
	}
	rate, err := c.ledger.CorrectRate(r.Context(), scope, in.Operation, r.PathValue("rate"), in.Value, in.Source)
	a.replyRate(w, http.StatusOK, rate, err)
}

func (a *api) deleteRate(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
	}
	if !a.read(w, r, &in) {
		return
	}
	if err := c.ledger.DeleteRate(r.Context(), scope, in.Operation, r.PathValue("rate")); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
