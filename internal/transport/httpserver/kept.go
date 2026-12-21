package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// getTrend reads the monthly reports of two years and the year before them.
func (a *api) getTrend(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	query := r.URL.Query()
	t, err := c.forecasts.Trend(r.Context(), scope, query.Get("category"), ledger.Date(query.Get("today")))
	if err != nil {
		a.fail(w, err)
		return
	}
	type lineView struct {
		Key        string   `json:"key"`
		Amounts    []string `json:"amounts"`
		YearBefore []string `json:"year_before"`
		Year       string   `json:"year"`
		Before     string   `json:"before"`
	}
	all := func(amounts []money.Amount) (out []string) {
		for _, one := range amounts {
			out = append(out, one.Decimal())
		}
		return out
	}
	out := struct {
		Today       ledger.Date `json:"today"`
		Currency    string      `json:"currency"`
		CategoryID  string      `json:"category_id"`
		Months      []string    `json:"months"`
		Lines       []lineView  `json:"lines"`
		Unconverted []string    `json:"unconverted"`
	}{t.Today, t.Currency, t.CategoryID, t.Months, []lineView{}, t.Unconverted}
	for _, l := range t.Lines {
		out.Lines = append(out.Lines, lineView{l.Key, all(l.Amounts), all(l.YearBefore), l.Year.Decimal(), l.Before.Decimal()})
	}
	reply(w, http.StatusOK, out)
}

type keptView struct {
	ID       string      `json:"id"`
	Note     string      `json:"note"`
	KeptBy   string      `json:"kept_by"`
	KeptAt   time.Time   `json:"kept_at"`
	Program  string      `json:"program"`
	Method   int         `json:"method"`
	Today    ledger.Date `json:"today"`
	First    string      `json:"first_month"`
	Currency string      `json:"currency"`
}

func viewKept(k forecast.Kept) keptView {
	f := k.Forecast
	return keptView{k.ID, k.Note, k.KeptBy, k.KeptAt, k.Program, f.Method, f.Settings.Today, f.Settings.First, f.Currency}
}

func (a *api) getKept(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	all, err := c.forecasts.KeptForecasts(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []keptView{}
	for _, k := range all {
		out = append(out, viewKept(k))
	}
	reply(w, http.StatusOK, out)
}

// keep calculates the forecast with the day of the server, so that it cannot
// know what came after it.
func (a *api) keep(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string   `json:"operation"`
		Note      string   `json:"note"`
		First     string   `json:"first_month"`
		Complete  []string `json:"complete"`
	}
	if !a.read(w, r, &in) {
		return
	}
	today := ledger.Date(time.Now().Format(time.DateOnly))
	id, err := c.forecasts.Keep(r.Context(), scope, in.Operation, in.Note, forecast.Settings{Today: today, First: in.First, Complete: in.Complete})
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *api) forget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	a.done(w, c.forecasts.Forget(r.Context(), scope, r.PathValue("kept")))
}

// checkKept compares only. It is a POST like the forecast.
func (a *api) checkKept(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Today    ledger.Date `json:"today"`
		Complete []string    `json:"complete"`
	}
	if !a.read(w, r, &in) {
		return
	}
	if in.Today == "" {
		in.Today = ledger.Date(time.Now().Format(time.DateOnly))
	}
	check, err := c.forecasts.CheckKept(r.Context(), scope, r.PathValue("kept"), in.Today, in.Complete)
	if err != nil {
		a.fail(w, err)
		return
	}
	type monthView struct {
		Month    string   `json:"month"`
		Open     bool     `json:"open"`
		Over     bool     `json:"over"`
		Missing  []string `json:"missing"`
		Compared bool     `json:"compared"`
	}
	type sumsView struct {
		Planned  *string `json:"planned"`
		Usual    *string `json:"usual"`
		Happened string  `json:"happened"`
	}
	type rowView struct {
		CategoryID string          `json:"category_id,omitempty"`
		Movement   budget.Movement `json:"movement,omitempty"`
		Kept       estimateView    `json:"kept"`
		Now        yearView        `json:"now"`
		Sums       sumsView        `json:"sums"`
	}
	view := func(one forecast.Checked) (v rowView, err error) {
		v.CategoryID, v.Movement = one.CategoryID, one.Movement
		if v.Kept, err = viewEstimate(one.Row); err != nil {
			return v, err
		}
		if v.Now, err = viewYear(one.Now); err != nil {
			return v, err
		}
		v.Sums = sumsView{decimal(one.Sums.Planned), decimal(one.Sums.Usual), one.Sums.Happened.Decimal()}
		return v, nil
	}
	out := struct {
		Kept        keptView           `json:"kept"`
		Today       ledger.Date        `json:"today"`
		Months      []monthView        `json:"months"`
		Rows        []rowView          `json:"rows"`
		Totals      map[string]rowView `json:"totals"`
		Unconverted []string           `json:"unconverted"`
	}{viewKept(check.Kept), check.Today, []monthView{}, []rowView{}, map[string]rowView{}, check.Unconverted}
	for _, m := range check.Months {
		out.Months = append(out.Months, monthView{m.Month, m.Open, m.Over, m.Missing, m.Compared})
	}
	for _, one := range check.Rows {
		v, err := view(one)
		if err != nil {
			a.fail(w, err)
			return
		}
		out.Rows = append(out.Rows, v)
	}
	for name, one := range map[string]forecast.Checked{"income": check.Totals.Income, "expenses": check.Totals.Expenses,
		"sent": check.Totals.Sent, "received": check.Totals.Received, "left": check.Totals.Left} {
		if out.Totals[name], err = view(one); err != nil {
			a.fail(w, err)
			return
		}
	}
	reply(w, http.StatusOK, out)
}
