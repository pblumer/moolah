package forecast

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

var (
	// ErrScenarioNotFound is a scenario that does not exist in the space.
	ErrScenarioNotFound = errors.New("no such scenario")
	// ErrScenarioInvalid is a scenario that cannot be applied.
	ErrScenarioInvalid = errors.New("a scenario needs a name and changes with a category or recurring payment, months and an amount")
	// ErrNoBudget is a draft without an adopted budget of the same twelve months.
	ErrNoBudget = errors.New("a draft needs an adopted budget of these twelve months")
)

const (
	maxScenarioName    = 64
	maxScenarioChanges = 50
	maxScenarioNote    = 200
)

// ScenarioKind says what a change does.
type ScenarioKind string

const (
	// Once is an amount more in one month, or less if negative.
	Once ScenarioKind = "once"
	// Regular is an amount more in each month from one to another.
	Regular ScenarioKind = "regular"
	// Instead is another whole amount of a category in each month from one on.
	Instead ScenarioKind = "instead"
	// Repeat is another amount or end for a recurring payment.
	Repeat ScenarioKind = "recurring"
)

// ScenarioChange is one change. Amounts are in the currency of the space and
// go in the direction of the category: more expense, or more income.
type ScenarioChange struct {
	Kind        ScenarioKind `json:"kind"`
	CategoryID  string       `json:"category_id"`  // all but Repeat
	RecurringID string       `json:"recurring_id"` // Repeat
	From        string       `json:"from"`         // month
	// To is the last month of Regular, or for Repeat the last month in which
	// the payment comes; empty if it does not end.
	To     string `json:"to"`
	Amount string `json:"amount"` // empty for Repeat that only ends
	Note   string `json:"note"`
}

// Scenario is a named list of changes. Only the changes are stored; they are
// applied to the current forecast each time. See ADR-0014.
type Scenario struct {
	ID        string
	Name      string
	Changes   []ScenarioChange
	Version   int64
	ChangedBy string
	ChangedAt time.Time
}

// ScenarioInput is what a person enters.
type ScenarioInput struct {
	Name    string           `json:"name"`
	Changes []ScenarioChange `json:"changes"`
}

// Scenarios keeps scenarios apart from the ledger and the budgets.
type Scenarios interface {
	Scenarios(ctx context.Context, scope space.Scope) ([]Scenario, error)
	AddScenario(ctx context.Context, scope space.Scope, op ledger.Operation, s Scenario) (string, error)
	ChangeScenario(ctx context.Context, scope space.Scope, s Scenario) error
	DeleteScenario(ctx context.Context, scope space.Scope, id string, version int64) error
}

// effect is a change as calculated, with positions in the twelve months.
type effect struct {
	ScenarioChange
	line     string
	amount   *money.Amount
	from, to int // inclusive; to may be past the end
}

// month reads a month of the change, and its position in the twelve, which
// may be before or after them.
func (f facts) month(m string) (int, bool) {
	t, err := time.Parse("2006-01", m)
	if err != nil || m == "" {
		return 0, false
	}
	first, _ := time.Parse("2006-01", f.names[0])
	return (t.Year()-first.Year())*12 + int(t.Month()) - int(first.Month()), true
}

// effects reads the changes for the twelve months; what cannot be read is an
// error, because it was checked when it was saved.
func (f facts) effects(changes []ScenarioChange) ([]effect, error) {
	lineOf := f.lines()
	var out []effect
	for _, c := range changes {
		e := effect{ScenarioChange: c, line: lineOf(c.CategoryID), to: budget.Months}
		var ok bool
		if e.from, ok = f.month(c.From); !ok {
			return nil, ErrScenarioInvalid
		}
		switch c.Kind {
		case Once:
			e.to = e.from
		case Regular:
			if e.to, ok = f.month(c.To); !ok {
				return nil, ErrScenarioInvalid
			}
		case Repeat:
			if c.To != "" {
				if e.to, ok = f.month(c.To); !ok {
					return nil, ErrScenarioInvalid
				}
			}
		}
		if c.Amount != "" {
			a, err := money.Parse(c.Amount, f.currency)
			if err != nil {
				return nil, err
			}
			e.amount = &a
		}
		out = append(out, e)
	}
	return out, nil
}

// apply changes the estimate of an open month by the scenario, and returns
// what it changed by line.
func (f facts) apply(i int, result, happened amounts) (amounts, error) {
	changed := amounts{}
	add := func(line string, by money.Amount) error {
		if err := result.add(line, by); err != nil {
			return err
		}
		return changed.add(line, by)
	}
	for _, e := range f.scenario {
		if i < e.from || i > e.to && e.Kind != Repeat {
			continue
		}
		switch e.Kind {
		case Once, Regular:
			if err := add(e.line, *e.amount); err != nil {
				return nil, err
			}
		case Instead:
			// Not less than what already happened in the month.
			whole := *e.amount
			if h, ok := happened[e.line]; ok && h.Minor() > whole.Minor() {
				whole = h
			}
			before, ok := result[e.line]
			if !ok {
				before = f.zero
			}
			by, err := whole.Sub(before)
			if err != nil {
				return nil, err
			}
			if err := add(e.line, by); err != nil {
				return nil, err
			}
		case Repeat:
			for _, d := range f.dues {
				if d.RecurringID != e.RecurringID || d.paid || d.month != i {
					continue
				}
				by, err := d.change(e, i, f.zero)
				if err != nil {
					return nil, err
				}
				if err := add(f.lines()(d.category), by); err != nil {
					return nil, err
				}
			}
		}
	}
	return changed, nil
}

// change returns what a scenario changes about a due payment in a month, in
// the currency of the forecast. A payment in another currency stays.
func (d due) change(e effect, i int, zero money.Amount) (money.Amount, error) {
	if d.original.Currency() != zero.Currency() || i < e.from {
		return zero, nil
	}
	if i > e.to {
		return d.Amount.Neg(), nil
	}
	if e.amount == nil {
		return zero, nil
	}
	return e.amount.Sub(d.Amount)
}

// rescheduled applies the scenario to the due payments, for the balances.
func (f facts) rescheduled() ([]due, error) {
	out := slices.Clone(f.dues)
	for _, e := range f.scenario {
		if e.Kind != Repeat {
			continue
		}
		for k, d := range out {
			if d.RecurringID != e.RecurringID || d.paid || d.month < 0 {
				continue
			}
			by, err := d.change(e, d.month, f.zero)
			if err != nil {
				return nil, err
			}
			if out[k].Amount, err = d.Amount.Add(by); err != nil {
				return nil, err
			}
			if out[k].original, err = d.original.Add(by); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// Comparison is the forecast and the balances without and with a scenario.
type Comparison struct {
	Scenario      Scenario
	Without, With Forecast
	Before, After Balances
	// Changes is, for the planned and the usual estimate, what the scenario
	// changed by line and month.
	Planned, Usual map[string]budget.Year
}

// check validates and normalizes what a person entered.
func (s *Service) checkScenario(ctx context.Context, scope space.Scope, in ScenarioInput) (Scenario, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxScenarioName || len(in.Changes) == 0 || len(in.Changes) > maxScenarioChanges {
		return Scenario{}, ErrScenarioInvalid
	}
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Scenario{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Scenario{}, err
	}
	category := map[string]bool{}
	for _, a := range accounts {
		category[a.ID] = a.Kind == ledger.Category && !a.Closed && !a.Uncategorized
	}
	month := func(m string) bool {
		_, err := time.Parse("2006-01", m)
		return err == nil && len(m) == 7
	}
	out := Scenario{Name: name}
	for _, c := range in.Changes {
		c.Note = strings.TrimSpace(c.Note)
		if utf8.RuneCountInString(c.Note) > maxScenarioNote || !month(c.From) {
			return Scenario{}, ErrScenarioInvalid
		}
		if c.Amount != "" {
			a, err := money.Parse(c.Amount, about.Currency)
			if err != nil {
				return Scenario{}, err
			}
			c.Amount = a.Decimal()
		}
		ok := false
		switch c.Kind {
		case Once:
			ok = category[c.CategoryID] && c.RecurringID == "" && c.To == "" && c.Amount != ""
		case Regular:
			ok = category[c.CategoryID] && c.RecurringID == "" && month(c.To) && c.To >= c.From && c.Amount != ""
		case Instead:
			ok = category[c.CategoryID] && c.RecurringID == "" && c.To == "" && c.Amount != "" && !strings.HasPrefix(c.Amount, "-")
		case Repeat:
			ok = c.CategoryID == "" && c.RecurringID != "" && len(c.RecurringID) <= 64 && (c.To == "" || month(c.To) && c.To >= c.From) &&
				(c.Amount != "" || c.To != "") && !strings.HasPrefix(c.Amount, "-")
		}
		if !ok {
			return Scenario{}, ErrScenarioInvalid
		}
		out.Changes = append(out.Changes, c)
	}
	return out, nil
}

// List returns the scenarios of a space; everybody with access may see them.
func (s *Service) List(ctx context.Context, scope space.Scope) ([]Scenario, error) {
	return s.scenarios.Scenarios(ctx, scope)
}

func (s *Service) scenario(ctx context.Context, scope space.Scope, id string) (Scenario, error) {
	all, err := s.scenarios.Scenarios(ctx, scope)
	if err != nil {
		return Scenario{}, err
	}
	at := slices.IndexFunc(all, func(one Scenario) bool { return one.ID == id })
	if at < 0 {
		return Scenario{}, ErrScenarioNotFound
	}
	return all[at], nil
}

// Add stores a new scenario. Reviewers may prepare scenarios.
func (s *Service) Add(ctx context.Context, scope space.Scope, operation string, in ScenarioInput) (string, error) {
	if !scope.Can(space.Prepare) {
		return "", space.ErrForbidden
	}
	op, err := ledger.NewOperation(scope, operation, "scenario.add", in)
	if err != nil {
		return "", err
	}
	one, err := s.checkScenario(ctx, scope, in)
	if err != nil {
		return "", err
	}
	one.ID = uuid.NewV7().String()
	return s.scenarios.AddScenario(ctx, scope, op, one)
}

// Change replaces the name and the changes.
func (s *Service) Change(ctx context.Context, scope space.Scope, id string, version int64, in ScenarioInput) error {
	if !scope.Can(space.Prepare) {
		return space.ErrForbidden
	}
	if _, err := s.scenario(ctx, scope, id); err != nil { // before its changes, which name categories of the space
		return err
	}
	one, err := s.checkScenario(ctx, scope, in)
	if err != nil {
		return err
	}
	one.ID, one.Version = id, version
	return s.scenarios.ChangeScenario(ctx, scope, one)
}

// Delete removes a scenario. Nothing else changes.
func (s *Service) Delete(ctx context.Context, scope space.Scope, id string, version int64) error {
	if !scope.Can(space.Prepare) {
		return space.ErrForbidden
	}
	return s.scenarios.DeleteScenario(ctx, scope, id, version)
}

// Compare calculates the forecast and the balances once without and once with
// a scenario, from the same facts. It records nothing.
func (s *Service) Compare(ctx context.Context, scope space.Scope, id string, in Settings) (Comparison, error) {
	one, err := s.scenario(ctx, scope, id)
	if err != nil {
		return Comparison{}, err
	}
	f, err := s.facts(ctx, scope, in)
	if err != nil {
		return Comparison{}, err
	}
	c, err := s.cashOf(ctx, scope, f)
	if err != nil {
		return Comparison{}, err
	}
	out := Comparison{Scenario: one}
	if out.Without, out.Before, err = s.both(ctx, scope, c); err != nil {
		return Comparison{}, err
	}
	if c.facts.scenario, err = f.effects(one.Changes); err != nil {
		return Comparison{}, err
	}
	c.facts.changed = map[string]*[2]budget.Year{}
	if out.With, out.After, err = s.both(ctx, scope, c); err != nil {
		return Comparison{}, err
	}
	out.Planned, out.Usual = map[string]budget.Year{}, map[string]budget.Year{}
	for line, years := range c.facts.changed {
		for k, to := range []map[string]budget.Year{out.Planned, out.Usual} {
			if slices.ContainsFunc(years[k][:], func(a money.Amount) bool { return a.Sign() != 0 }) {
				to[line] = years[k]
			}
		}
	}
	return out, nil
}

// both calculates the forecast and the balances of the facts in c.
func (s *Service) both(ctx context.Context, scope space.Scope, c cash) (Forecast, Balances, error) {
	var err error
	if c.forecast, err = c.facts.calculate(); err != nil {
		return Forecast{}, Balances{}, err
	}
	if c.facts.dues, err = c.facts.rescheduled(); err != nil {
		return Forecast{}, Balances{}, err
	}
	out, err := c.calculate()
	if err != nil {
		return Forecast{}, Balances{}, err
	}
	return c.forecast, out, s.total(ctx, scope, c, &out)
}

// Draft makes a budget draft of the adopted budget of the twelve months with
// what the scenario changes as planned. Somebody still has to adopt it.
func (s *Service) Draft(ctx context.Context, scope space.Scope, operation, id string, in Settings) (string, error) {
	if !scope.Can(space.Prepare) {
		return "", space.ErrForbidden
	}
	c, err := s.Compare(ctx, scope, id, in)
	if err != nil {
		return "", err
	}
	budgets, err := s.budgets.Budgets(ctx, scope)
	if err != nil {
		return "", err
	}
	at := slices.IndexFunc(budgets, func(b budget.Budget) bool { return b.First == c.With.Settings.First && adopted(b) != "" })
	if at < 0 || c.With.Currency != budgets[at].Currency {
		return "", ErrNoBudget
	}
	base, err := s.budgets.Revision(ctx, scope, adopted(budgets[at]))
	if err != nil {
		return "", err
	}
	zero, err := money.Restore(0, base.Currency, base.Scale)
	if err != nil {
		return "", err
	}
	lines := map[string]budget.Year{}
	var order []string
	for _, l := range base.Lines {
		key := l.CategoryID + string(l.Movement)
		lines[key], order = l.Amounts, append(order, key)
	}
	for key, by := range c.Planned {
		year, ok := lines[key]
		if !ok {
			for i := range year {
				year[i] = zero
			}
			order = append(order, key)
		}
		for i := range year {
			if year[i], err = year[i].Add(by[i]); err != nil {
				return "", err
			}
			if year[i].Sign() < 0 { // a budget plans nothing below zero
				year[i] = zero
			}
		}
		lines[key] = year
	}
	var input []budget.LineInput
	for _, key := range order {
		l := budget.LineInput{CategoryID: key}
		if key == string(budget.Sent) || key == string(budget.Received) {
			l = budget.LineInput{Movement: budget.Movement(key)}
		}
		for _, a := range lines[key] {
			l.Amounts = append(l.Amounts, a.Decimal())
		}
		input = append(input, l)
	}
	r, err := s.budgets.Start(ctx, scope, operation, base.First, base.ID)
	if err != nil {
		return "", err
	}
	if _, err := s.budgets.Save(ctx, scope, r.ID, r.Version, input); err != nil {
		return "", err
	}
	return r.ID, nil
}
