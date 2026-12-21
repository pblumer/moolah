package httpserver

import (
	"net/http"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/space"
)

type scenarioView struct {
	ID        string                    `json:"id"`
	Name      string                    `json:"name"`
	Changes   []forecast.ScenarioChange `json:"changes"`
	Version   int64                     `json:"version"`
	ChangedBy string                    `json:"changed_by"`
	ChangedAt time.Time                 `json:"changed_at"`
}

func viewScenario(s forecast.Scenario) scenarioView {
	return scenarioView{s.ID, s.Name, append([]forecast.ScenarioChange{}, s.Changes...), s.Version, s.ChangedBy, s.ChangedAt}
}

func (a *api) getScenarios(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	all, err := c.forecasts.List(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []scenarioView{}
	for _, s := range all {
		out = append(out, viewScenario(s))
	}
	reply(w, http.StatusOK, out)
}

func (a *api) addScenario(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		forecast.ScenarioInput
	}
	if !a.read(w, r, &in) {
		return
	}
	id, err := c.forecasts.Add(r.Context(), scope, in.Operation, in.ScenarioInput)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *api) changeScenario(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		forecast.ScenarioInput
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.forecasts.Change(r.Context(), scope, r.PathValue("scenario"), in.Version, in.ScenarioInput))
}

func (a *api) deleteScenario(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.forecasts.Delete(r.Context(), scope, r.PathValue("scenario"), in.Version))
}

// compareScenario calculates only, like the forecast.
func (a *api) compareScenario(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in forecast.Settings
	if !a.read(w, r, &in) {
		return
	}
	got, err := c.forecasts.Compare(r.Context(), scope, r.PathValue("scenario"), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	type sideView struct {
		Left yearView  `json:"left"` // income less expenses and movements, by month
		Low  pointView `json:"low"`
		End  string    `json:"end"`
	}
	type lineView struct {
		CategoryID string          `json:"category_id,omitempty"`
		Movement   budget.Movement `json:"movement,omitempty"`
		By         yearView        `json:"by"`
	}
	type estimateView struct {
		Without *sideView  `json:"without"` // nil if the balances cannot be calculated
		With    *sideView  `json:"with"`
		Lines   []lineView `json:"lines"`
	}
	out := struct {
		Scenario scenarioView      `json:"scenario"`
		Settings forecast.Settings `json:"settings"`
		Currency string            `json:"currency"`
		Months   []string          `json:"months"`
		Open     []bool            `json:"open"`
		Planned  *estimateView     `json:"planned"`
		Usual    *estimateView     `json:"usual"`
	}{Scenario: viewScenario(got.Scenario), Settings: got.With.Settings, Currency: got.With.Currency}
	for _, m := range got.With.Months {
		out.Months, out.Open = append(out.Months, m.Month), append(out.Open, m.Open)
	}
	side := func(f forecast.Forecast, estimate func(forecast.Row) *budget.Year, course *forecast.Course) (*sideView, error) {
		year := estimate(f.Totals.Left)
		if year == nil || course == nil {
			return nil, nil
		}
		left, err := viewYear(*year)
		if err != nil {
			return nil, err
		}
		return &sideView{left, pointView{course.Low.Date, course.Low.Amount.Decimal()}, course.End.Decimal()}, nil
	}
	for _, e := range []struct {
		to       **estimateView
		estimate func(forecast.Row) *budget.Year
		course   func(forecast.Total) *forecast.Course
		lines    map[string]budget.Year
	}{
		{&out.Planned, func(r forecast.Row) *budget.Year { return r.Planned }, func(t forecast.Total) *forecast.Course { return t.Planned }, got.Planned},
		{&out.Usual, func(r forecast.Row) *budget.Year { return r.Usual }, func(t forecast.Total) *forecast.Course { return t.Usual }, got.Usual},
	} {
		if e.estimate(got.With.Totals.Left) == nil {
			continue
		}
		v := &estimateView{Lines: []lineView{}}
		if v.Without, err = side(got.Without, e.estimate, e.course(got.Before.Total)); err != nil {
			a.fail(w, err)
			return
		}
		if v.With, err = side(got.With, e.estimate, e.course(got.After.Total)); err != nil {
			a.fail(w, err)
			return
		}
		keys := make([]string, 0, len(e.lines))
		for key := range e.lines {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			by, err := viewYear(e.lines[key])
			if err != nil {
				a.fail(w, err)
				return
			}
			l := lineView{CategoryID: key, By: by}
			if key == string(budget.Sent) || key == string(budget.Received) {
				l = lineView{Movement: budget.Movement(key), By: by}
			}
			v.Lines = append(v.Lines, l)
		}
		*e.to = v
	}
	reply(w, http.StatusOK, out)
}

func (a *api) draftScenario(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		forecast.Settings
	}
	if !a.read(w, r, &in) {
		return
	}
	id, err := c.forecasts.Draft(r.Context(), scope, in.Operation, r.PathValue("scenario"), in.Settings)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]string{"id": id})
}
