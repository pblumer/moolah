package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

type transferView struct {
	ID string `json:"id"`
	recurring.TransferInput
	Version   int64     `json:"version"`
	ChangedBy string    `json:"changed_by"`
	ChangedAt time.Time `json:"changed_at"`
	// Last is the newest transfer that was recognized.
	Last *seriesPaymentView `json:"last,omitempty"`
}

func viewTransfer(t recurring.Transfer, last *recurring.Payment) transferView {
	amount := ""
	if !t.Bill() {
		amount = t.Amount.Decimal()
	}
	v := transferView{t.ID, recurring.TransferInput{State: t.State, FromID: t.FromID, ToID: t.ToID, Interval: t.Interval, Due: t.Due,
		Amount: amount, Currency: t.Amount.Currency()}, t.Version, t.ChangedBy, t.ChangedAt, nil}
	if last != nil {
		p := viewSeriesPayment(*last)
		v.Last = &p
	}
	return v
}

func (a *api) getTransfers(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	all, err := c.transfers.Overview(r.Context(), scope, ledger.Date(r.URL.Query().Get("today")))
	if err != nil {
		a.fail(w, err)
		return
	}
	type candidateView struct {
		FromID   string              `json:"from_id"`
		ToID     string              `json:"to_id"`
		Interval int                 `json:"interval"`
		Due      ledger.Date         `json:"due"`
		Amount   string              `json:"amount"` // the last one
		Currency string              `json:"currency"`
		Payments []seriesPaymentView `json:"payments"`
	}
	out := struct {
		Confirmed  []transferView  `json:"confirmed"`
		Rejected   []transferView  `json:"rejected"`
		Candidates []candidateView `json:"candidates"`
	}{[]transferView{}, []transferView{}, []candidateView{}}
	for _, k := range all.Confirmed {
		out.Confirmed = append(out.Confirmed, viewTransfer(k.Transfer, k.Last))
	}
	for _, t := range all.Rejected {
		out.Rejected = append(out.Rejected, viewTransfer(t, nil))
	}
	for _, s := range all.Candidates {
		last := s.Last()
		v := candidateView{last.AccountID, last.CategoryID, s.Interval, s.Due, last.Amount.Decimal(), last.Amount.Currency(), nil}
		for _, p := range s.Payments {
			v.Payments = append(v.Payments, viewSeriesPayment(p))
		}
		out.Candidates = append(out.Candidates, v)
	}
	reply(w, http.StatusOK, out)
}

func (a *api) addTransfer(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string   `json:"operation"`
		Payments  []string `json:"payments"`
		recurring.TransferInput
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.transfers.Add(r.Context(), scope, in.Operation, in.TransferInput, in.Payments))
}

func (a *api) changeTransfer(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		recurring.TransferInput
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.transfers.Change(r.Context(), scope, r.PathValue("transfer"), in.Version, in.TransferInput))
}

func (a *api) deleteTransfer(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.transfers.Delete(r.Context(), scope, r.PathValue("transfer"), in.Version))
}

func (a *api) setLimit(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64  `json:"version"`
		Amount  string `json:"amount"` // empty for the usual one
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.forecasts.SetLimit(r.Context(), scope, r.PathValue("account"), in.Version, in.Amount))
}

type pointView struct {
	Date   ledger.Date `json:"date"`
	Amount string      `json:"amount"`
}

type expectedView struct {
	Kind   forecast.ChangeKind `json:"kind"`
	Of     string              `json:"of"`
	Amount string              `json:"amount"`
}

type courseView struct {
	First   ledger.Date    `json:"first,omitempty"`
	Days    []string       `json:"days"`
	Low     pointView      `json:"low"`
	End     string         `json:"end"`
	Below   *pointView     `json:"below,omitempty"`
	Changes []expectedView `json:"changes"`
}

func viewCourse(c *forecast.Course) *courseView {
	if c == nil {
		return nil
	}
	v := &courseView{c.First, []string{}, pointView{c.Low.Date, c.Low.Amount.Decimal()}, c.End.Decimal(), nil, []expectedView{}}
	for _, day := range c.Days {
		v.Days = append(v.Days, day.Decimal())
	}
	if c.Below != nil {
		v.Below = &pointView{c.Below.Date, c.Below.Amount.Decimal()}
	}
	for _, ch := range c.Changes {
		v.Changes = append(v.Changes, expectedView{ch.Kind, ch.Of, ch.Amount.Decimal()})
	}
	return v
}

func decimal(a *money.Amount) *string {
	if a == nil {
		return nil
	}
	d := a.Decimal()
	return &d
}

// balances calculates only, like the forecast.
func (a *api) balances(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in forecast.Settings
	if !a.read(w, r, &in) {
		return
	}
	b, err := c.forecasts.Balances(r.Context(), scope, in)
	if err != nil {
		a.fail(w, err)
		return
	}
	type accountView struct {
		AccountID    string      `json:"account_id"`
		Currency     string      `json:"currency"`
		Recorded     ledger.Date `json:"recorded"`
		Start        string      `json:"start"`
		Limit        *string     `json:"limit"`
		LimitVersion int64       `json:"limit_version"`
		Planned      *courseView `json:"planned,omitempty"`
		Usual        *courseView `json:"usual,omitempty"`
	}
	type totalView struct {
		Planned     *courseView `json:"planned,omitempty"`
		Usual       *courseView `json:"usual,omitempty"`
		Unconverted []string    `json:"unconverted"`
	}
	out := struct {
		Method   int               `json:"method"`
		Settings forecast.Settings `json:"settings"`
		Currency string            `json:"currency"`
		Accounts []accountView     `json:"accounts"`
		Total    totalView         `json:"total"`
		Unplaced []string          `json:"unplaced"`
	}{b.Method, b.Settings, b.Currency, []accountView{}, totalView{viewCourse(b.Total.Planned), viewCourse(b.Total.Usual),
		append([]string{}, b.Total.Unconverted...)}, append([]string{}, b.Unplaced...)}
	for _, one := range b.Accounts {
		out.Accounts = append(out.Accounts, accountView{one.AccountID, one.Start.Currency(), one.Recorded, one.Start.Decimal(), decimal(one.Limit),
			one.LimitVersion, viewCourse(one.Planned), viewCourse(one.Usual)})
	}
	reply(w, http.StatusOK, out)
}
