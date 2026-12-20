package budget

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

const (
	// method counts the ways of calculating. Change it with the result.
	method = 1
	// lookBack is how many months are checked for records.
	lookBack = 36
	twoYears = 2 * Months
	// rounding is in units of the currency.
	rounding = 10
	// maxChoices limits lists in the settings.
	maxChoices = 1000
)

var (
	ErrHistory  = errors.New("no month can be used")
	ErrSettings = errors.New("the settings name an account or month that cannot be used")
	// ErrChanged is for a draft from a proposal that is no longer the same.
	ErrChanged = errors.New("the proposal changed since it was shown")
)

// Settings are what a person can choose. Empty ones are filled in.
type Settings struct {
	Today ledger.Date `json:"today"`
	First string      `json:"first_month"` // of the budget
	// Accounts are those whose payments count.
	Accounts []string `json:"accounts"`
	// Span is how many months until the last complete one to look at.
	Span int `json:"span"`
	// Months are the ones to use. Without them, all complete ones are.
	Months []string `json:"months"`
	// LeftOut are transactions that will not come back.
	LeftOut []string `json:"left_out"`
	// Season has the lines to distribute like in the last two years.
	Season []string `json:"season"`
}

// Proposal is a draft with its reasons. It is kept as it is, so amounts are
// decimal numbers in the currency of the budget.
type Proposal struct {
	Method   int             `json:"method"`
	Settings Settings        `json:"settings"` // as used
	Currency string          `json:"currency"`
	Accounts []AccountChoice `json:"accounts"`
	Months   []MonthChoice   `json:"months"` // oldest first
	Lines    []ProposedLine  `json:"lines"`
	OneOffs  []OneOff        `json:"one_offs"` // largest first
	// Undecided counts candidates for recurring payments.
	Undecided   int         `json:"undecided_recurring"`
	Skipped     []Skipped   `json:"skipped"`
	Unconverted []Uncounted `json:"unconverted"`
}

// AccountChoice is an account with payments. Regular ones have some in at
// least half of the months and are used unless a person chooses.
type AccountChoice struct {
	ID      string `json:"id"`
	Regular bool   `json:"regular"`
	Used    bool   `json:"used"`
}

// MonthChoice says whether a month is complete, and what is missing.
type MonthChoice struct {
	Month    string   `json:"month"`
	Complete bool     `json:"complete"`
	Recorded bool     `json:"recorded"` // it is not empty, so a person can choose it
	Used     bool     `json:"used"`
	Missing  []string `json:"missing"` // accounts
}

// ProposedLine explains itself: the recurring payments, then the rest as an
// average or with its season.
type ProposedLine struct {
	CategoryID string           `json:"category_id,omitempty"`
	Movement   Movement         `json:"movement,omitempty"`
	Amounts    []string         `json:"amounts"`
	Rest       string           `json:"rest"`    // of the used months, without recurring payments and what is left out
	Average    string           `json:"average"` // of the rest in a month
	Monthly    string           `json:"monthly"` // the average after rounding
	LeftOut    string           `json:"left_out"`
	Recurring  []ProposedRepeat `json:"recurring"`
	// Season is whether both years have the same pattern; Seasonal whether it
	// was used.
	Season   bool   `json:"season"`
	Seasonal bool   `json:"seasonal"`
	Trend    *Trend `json:"trend,omitempty"`
}

// ProposedRepeat is a confirmed recurring payment.
type ProposedRepeat struct {
	ID           string `json:"id"`
	Counterparty string `json:"counterparty"`
	Interval     int    `json:"interval"`
	Amount       string `json:"amount"`
	Times        int    `json:"times"`
	// Paid is the day of the payment that the amount comes from. Without it, the
	// amount is the one that a person confirmed.
	Paid ledger.Date `json:"paid,omitempty"`
}

// Trend compares the last twelve months with the twelve before.
type Trend struct {
	Before string `json:"before"`
	Recent string `json:"recent"`
}

// OneOff is a large expense that may not come back.
type OneOff struct {
	TransactionID string      `json:"transaction_id"`
	Date          ledger.Date `json:"date"`
	Counterparty  string      `json:"counterparty"`
	CategoryID    string      `json:"category_id"`
	Amount        string      `json:"amount"` // less refunds
	LeftOut       bool        `json:"left_out"`
}

// Why a category has no line.
const (
	Uncategorized = "uncategorized"
	Closed        = "closed"
	Negative      = "negative" // more came back than was spent
)

// Skipped is what the used months have, but the budget cannot.
type Skipped struct {
	Reason     string `json:"reason"`
	CategoryID string `json:"category_id"`
	Amount     string `json:"amount"`
}

// Uncounted are payments without an exchange rate.
type Uncounted struct {
	Currency string `json:"currency"`
	Count    int    `json:"count"`
}

// Fingerprint changes with anything in the proposal.
func (p Proposal) Fingerprint() (string, error) {
	content, err := json.Marshal(p)
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), err
}

// Recurring knows the payments that come back.
type Recurring interface {
	Overview(ctx context.Context, scope space.Scope, today ledger.Date) (recurring.Overview, error)
}

// repeat is a confirmed payment in the currency of the budget.
type repeat struct {
	ProposedRepeat
	line   string
	amount money.Amount
	due    [Months]int // how many times in each month
}

// facts are all that a proposal depends on, besides the settings.
type facts struct {
	currency   string
	accounts   []ledger.Account
	parts      []ledger.HistoryPart // of the last months, oldest first
	records    map[string]ledger.Records
	repeats    []repeat
	known      []recurring.Known
	paid       map[string]bool // by transaction and category: belongs to a recurring payment
	candidates map[string]bool // the same for what is not decided
	undecided  int
}

// Propose calculates a budget from the history. It records nothing.
func (s *Service) Propose(ctx context.Context, scope space.Scope, in Settings) (Proposal, error) {
	p, _, err := s.propose(ctx, scope, in)
	return p, err
}

func (s *Service) propose(ctx context.Context, scope space.Scope, in Settings) (Proposal, []Line, error) {
	if !scope.Can(space.Prepare) {
		return Proposal{}, nil, space.ErrForbidden
	}
	if _, err := ledger.ParseDate(string(in.Today)); err != nil {
		return Proposal{}, nil, err
	}
	if _, err := ledger.ParseDate(in.First + "-01"); err != nil {
		return Proposal{}, nil, ErrMonth
	}
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Proposal{}, nil, err
	}
	currency := about.Currency
	budgets, err := s.store.Budgets(ctx, scope)
	if err != nil {
		return Proposal{}, nil, err
	}
	for _, b := range budgets {
		if b.First == in.First { // keeps its currency
			currency = b.Currency
		}
	}
	f, err := s.facts(ctx, scope, in.Today, in.First, currency)
	if err != nil {
		return Proposal{}, nil, err
	}
	return f.propose(in)
}

// Usual is what twelve months look like if everything goes on as before. The
// months of the proposal say how far the records reach.
type Usual struct {
	Proposal Proposal
	Lines    []Line // none without a complete month
	Known    []recurring.Known
}

// Usual calculates like a proposal, for a day and a first month that were
// checked before. It prepares nothing, so everybody may see it.
func (s *Service) Usual(ctx context.Context, scope space.Scope, in Settings, currency string) (Usual, error) {
	f, err := s.facts(ctx, scope, in.Today, in.First, currency)
	if err != nil {
		return Usual{}, err
	}
	proposal, lines, err := f.propose(in)
	return Usual{proposal, lines, f.known}, err
}

func (s *Service) facts(ctx context.Context, scope space.Scope, today ledger.Date, first, currency string) (f facts, err error) {
	f.currency = currency
	if f.accounts, err = s.ledger.Accounts(ctx, scope); err != nil {
		return f, err
	}
	past := pastMonths(today)
	if f.parts, err = s.ledger.History(ctx, scope, ledger.Date(past[0]+"-01"), dayBefore(today[:8]+"01"), f.currency); err != nil {
		return f, err
	}
	if f.records, err = s.ledger.Records(ctx, scope); err != nil {
		return f, err
	}
	known, err := s.recurring.Overview(ctx, scope, today)
	if err != nil {
		return f, err
	}
	f.known = known.Confirmed
	f.paid, f.candidates, f.undecided = map[string]bool{}, map[string]bool{}, len(known.Candidates)
	for _, c := range known.Candidates {
		for _, p := range c.Payments {
			f.candidates[p.TransactionID+p.CategoryID] = true
		}
	}
	months := monthsFrom(first, Months+1)
	start, end := ledger.Date(months[0]+"-01"), dayBefore(ledger.Date(months[Months]+"-01"))
	for _, k := range known.Confirmed {
		for _, p := range k.Paid {
			f.paid[p.TransactionID+p.CategoryID] = true
		}
		amount, last := k.Expects()
		r := repeat{ProposedRepeat: ProposedRepeat{ID: k.ID, Counterparty: k.Counterparty, Interval: k.Interval}, line: k.CategoryID, amount: amount}
		if last {
			r.Paid = k.Last.Date
		}
		converted, ok, err := s.ledger.Converted(ctx, scope, amount, today, f.currency)
		if err != nil {
			return f, err
		}
		if ok {
			r.amount = converted
		}
		for _, day := range k.Between(start, end) {
			r.due[slices.Index(months, string(day[:7]))]++
			r.Times++
		}
		f.repeats = append(f.repeats, r)
	}
	return f, nil
}

// monthsFrom expects a month that was checked before.
func monthsFrom(first string, count int) (out []string) {
	start, err := time.Parse(time.DateOnly, first+"-01")
	if err != nil {
		return make([]string, count)
	}
	for i := range count {
		out = append(out, start.AddDate(0, i, 0).Format("2006-01"))
	}
	return out
}

// pastMonths are those before the current one, oldest first.
func pastMonths(today ledger.Date) []string {
	start, err := time.Parse(time.DateOnly, string(today[:8])+"01")
	if err != nil {
		return make([]string, lookBack)
	}
	return monthsFrom(start.AddDate(0, -lookBack, 0).Format("2006-01"), lookBack)
}

func dayBefore(d ledger.Date) ledger.Date {
	t, err := time.Parse(time.DateOnly, string(d))
	if err != nil {
		return d
	}
	return ledger.Date(t.AddDate(0, 0, -1).Format(time.DateOnly))
}

func holdsMoney(a ledger.Account) bool {
	return a.Kind == ledger.Bank || a.Kind == ledger.Cash || a.Kind == ledger.Card
}

// choose fills in the accounts and months.
func (f facts) choose(in Settings) (out Settings, accounts []AccountChoice, months []MonthChoice, err error) {
	past := pastMonths(in.Today)
	recorded := map[string]map[string]bool{} // months with a payment, by account
	for _, p := range f.parts {
		if recorded[p.AccountID] == nil {
			recorded[p.AccountID] = map[string]bool{}
		}
		recorded[p.AccountID][p.Month()] = true
	}
	out = in
	out.Accounts, out.Months = []string{}, []string{}
	for _, a := range f.accounts {
		if !holdsMoney(a) || len(recorded[a.ID]) == 0 {
			continue
		}
		// Transfers and opening balances count as records, so a savings account
		// with one payment is not a regular one.
		since := string(f.records[a.ID].First)
		first, last := slices.IndexFunc(past, func(m string) bool { return m >= since[:min(len(since), 7)] }), len(past)-1
		for a.Closed && !recorded[a.ID][past[last]] {
			last--
		}
		c := AccountChoice{ID: a.ID, Regular: 2*len(recorded[a.ID]) >= last-first+1}
		c.Used = c.Regular
		if len(in.Accounts) > 0 {
			c.Used = slices.Contains(in.Accounts, a.ID)
		}
		if c.Used {
			out.Accounts = append(out.Accounts, a.ID)
		}
		accounts = append(accounts, c)
	}
	for _, id := range in.Accounts {
		if !slices.Contains(out.Accounts, id) {
			return out, nil, nil, ErrSettings
		}
	}

	latest := -1
	for i, m := range past {
		c, open := MonthChoice{Month: m, Missing: []string{}}, false
		for _, a := range f.accounts {
			if !slices.Contains(out.Accounts, a.ID) {
				continue
			}
			c.Recorded = c.Recorded || recorded[a.ID][m]
			r := f.records[a.ID]
			if a.Closed && m > string(r.Last[:7]) {
				continue // its silence is no gap
			}
			if open = true; !r.Cover(m) {
				c.Missing = append(c.Missing, a.ID)
			}
		}
		if c.Complete = open && len(c.Missing) == 0; c.Complete {
			// Statements can show that there were no payments.
			c.Recorded, latest = true, i
		}
		months = append(months, c)
	}
	if latest < 0 {
		latest = len(past) - 1
	}
	if out.Span == 0 {
		// Whole years, so that no season counts twice.
		complete := func(span int) bool {
			return !slices.ContainsFunc(months[latest+1-span:latest+1], func(c MonthChoice) bool { return !c.Complete })
		}
		out.Span = twoYears
		if latest+1 >= Months && (latest+1 < twoYears || !complete(twoYears)) && complete(Months) {
			out.Span = Months
		}
	}
	if out.Span != Months && out.Span != twoYears {
		return out, nil, nil, ErrSettings
	}
	from := max(0, latest+1-out.Span)
	for i := range months {
		c := &months[i]
		c.Used = c.Complete && i >= from
		if len(in.Months) > 0 {
			c.Used = slices.Contains(in.Months, c.Month)
			if c.Used && (!c.Recorded || i < from) {
				return out, nil, nil, ErrSettings
			}
		}
		if c.Used {
			out.Months = append(out.Months, c.Month)
		}
	}
	for _, m := range in.Months {
		if !slices.Contains(out.Months, m) {
			return out, nil, nil, ErrSettings
		}
	}
	return out, accounts, months[from:], nil
}

// row collects what belongs to one line.
type row struct {
	account  ledger.Account // the category; empty for movements
	movement Movement
	rest     map[string]money.Amount // by month
	leftOut  money.Amount
	all      map[string]money.Amount // with recurring payments, without what is left out
	repeats  []repeat
	single   map[string]*OneOff // by transaction
	amounts  map[string]money.Amount
	order    int
}

func (f facts) propose(in Settings) (Proposal, []Line, error) {
	if len(in.LeftOut) > maxChoices || len(in.Season) > maxChoices || len(in.Accounts) > maxChoices {
		return Proposal{}, nil, ErrSettings
	}
	settings, accounts, months, err := f.choose(in)
	if err != nil {
		return Proposal{}, nil, err
	}
	out := Proposal{Method: method, Settings: settings, Currency: f.currency, Accounts: accounts, Months: months, Lines: []ProposedLine{},
		OneOffs: []OneOff{}, Undecided: f.undecided, Skipped: []Skipped{}, Unconverted: []Uncounted{}}
	if out.Accounts == nil {
		out.Accounts = []AccountChoice{}
	}
	out.Settings.LeftOut, out.Settings.Season = []string{}, []string{}
	n := len(settings.Months)
	if n == 0 {
		return out, nil, nil
	}
	zero, err := money.New(0, f.currency)
	if err != nil {
		return Proposal{}, nil, err
	}

	rows, err := f.rows(settings, zero, &out)
	if err != nil {
		return Proposal{}, nil, err
	}
	if err := findOneOffs(rows, n, &out); err != nil {
		return Proposal{}, nil, err
	}
	lines := []Line{}
	for _, r := range rows {
		explained, line, err := r.line(settings, zero)
		if err != nil {
			return Proposal{}, nil, err
		}
		if line == nil {
			if sum, err := total12(r.rest, settings.Months, zero); err != nil {
				return Proposal{}, nil, err
			} else if sum.Sign() < 0 {
				out.Skipped = append(out.Skipped, Skipped{Negative, r.account.ID, sum.Decimal()})
			}
			continue
		}
		if explained.Seasonal {
			out.Settings.Season = append(out.Settings.Season, line.key())
		}
		out.Lines, lines = append(out.Lines, explained), append(lines, *line)
	}
	return out, lines, nil
}

func (l Line) key() string { return l.CategoryID + string(l.Movement) }

func total12(amounts map[string]money.Amount, months []string, zero money.Amount) (sum money.Amount, err error) {
	sum = zero
	for _, m := range months {
		if a, ok := amounts[m]; ok {
			if sum, err = sum.Add(a); err != nil {
				return sum, err
			}
		}
	}
	return sum, nil
}

// lineOf says which line a category belongs to. The main category gets it if
// it is used itself or stands in for an archived subcategory, because then its
// subcategories cannot have their own.
func (f facts) lineOf(used map[string]bool) func(id string) (ledger.Account, string) {
	known, whole := map[string]ledger.Account{}, map[string]bool{}
	for _, a := range f.accounts {
		known[a.ID] = a
	}
	for id := range used {
		a := known[id]
		main := a
		if a.ParentID != "" {
			main = known[a.ParentID]
		}
		if !main.Closed && (a.ParentID == "" || a.Closed) {
			whole[main.ID] = true
		}
	}
	return func(id string) (ledger.Account, string) {
		a := known[id]
		if a.Uncategorized {
			return a, Uncategorized
		}
		if whole[a.ParentID] {
			a = known[a.ParentID]
		}
		if a.Closed {
			return a, Closed
		}
		return a, ""
	}
}

// rows adds up the used months. What cannot have a line goes into out.
func (f facts) rows(settings Settings, zero money.Amount, out *Proposal) ([]*row, error) {
	var parts []ledger.HistoryPart
	used, unconverted := map[string]bool{}, map[string]int{}
	for _, p := range f.parts {
		if !slices.Contains(settings.Accounts, p.AccountID) || !slices.Contains(settings.Months, p.Month()) {
			continue
		}
		if p.Amount.Currency() != f.currency {
			unconverted[p.Amount.Currency()]++
			continue
		}
		parts = append(parts, p)
		used[p.CategoryID] = used[p.CategoryID] || p.CategoryID != ""
	}
	for _, r := range f.repeats {
		if r.amount.Currency() != f.currency {
			unconverted[r.amount.Currency()]++
		} else {
			used[r.line] = true
		}
	}
	delete(used, "")
	line, order := f.lineOf(used), map[string]int{}
	for i, a := range f.accounts {
		order[a.ID] = i
	}
	rows, skipped := map[string]*row{}, map[string]*Skipped{}
	lost := map[string]money.Amount{}
	get := func(a ledger.Account, m Movement) *row {
		key := a.ID + string(m)
		if rows[key] == nil {
			rows[key] = &row{account: a, movement: m, rest: map[string]money.Amount{}, leftOut: zero, all: map[string]money.Amount{},
				single: map[string]*OneOff{}, amounts: map[string]money.Amount{}, order: order[a.ID]}
			if m != "" {
				rows[key].order = len(f.accounts)
			}
		}
		return rows[key]
	}
	plus := func(to map[string]money.Amount, key string, a money.Amount) (err error) {
		if sum, ok := to[key]; ok {
			a, err = a.Add(sum)
		}
		to[key] = a
		return err
	}
	for _, p := range parts {
		var r *row
		if p.CategoryID == "" {
			r = get(ledger.Account{}, Movement(p.Kind))
		} else {
			a, reason := line(p.CategoryID)
			if reason != "" {
				if skipped[a.ID] == nil {
					skipped[a.ID] = &Skipped{Reason: reason, CategoryID: a.ID}
				}
				if err := plus(lost, a.ID, p.Amount); err != nil {
					return nil, err
				}
				continue
			}
			r = get(a, "")
		}
		if slices.Contains(settings.LeftOut, p.TransactionID) && r.account.Type == ledger.Expense {
			if !slices.Contains(out.Settings.LeftOut, p.TransactionID) {
				out.Settings.LeftOut = append(out.Settings.LeftOut, p.TransactionID)
			}
			var err error
			if r.leftOut, err = r.leftOut.Add(p.Amount); err != nil {
				return nil, err
			}
		} else {
			if err := plus(r.all, p.Month(), p.Amount); err != nil {
				return nil, err
			}
			if f.paid[p.TransactionID+p.CategoryID] {
				continue
			}
			if err := plus(r.rest, p.Month(), p.Amount); err != nil {
				return nil, err
			}
		}
		if r.account.Type == ledger.Expense && !f.candidates[p.TransactionID+p.CategoryID] {
			if o := r.single[p.TransactionID]; o == nil || p.Kind == ledger.Spending {
				r.single[p.TransactionID] = &OneOff{p.TransactionID, p.Date, p.Counterparty, p.CategoryID, "",
					slices.Contains(settings.LeftOut, p.TransactionID)}
			}
			if err := plus(r.amounts, p.TransactionID, p.Amount); err != nil {
				return nil, err
			}
		}
	}
	for _, repeated := range f.repeats {
		if repeated.amount.Currency() != f.currency || repeated.Times == 0 {
			continue
		}
		a, reason := line(repeated.line)
		if reason != "" {
			continue // a payment of an archived category cannot be planned
		}
		r := get(a, "")
		repeated.Amount = repeated.amount.Decimal()
		r.repeats = append(r.repeats, repeated)
	}
	for _, a := range f.accounts {
		if s := skipped[a.ID]; s != nil && lost[a.ID].Sign() != 0 {
			s.Amount = lost[a.ID].Decimal()
			out.Skipped = append(out.Skipped, *s)
		}
	}
	for _, currency := range money.Currencies() {
		if count := unconverted[currency]; count > 0 {
			out.Unconverted = append(out.Unconverted, Uncounted{currency, count})
		}
	}
	slices.Sort(out.Settings.LeftOut)
	var sorted []*row
	for _, r := range rows {
		sorted = append(sorted, r)
	}
	slices.SortFunc(sorted, func(a, b *row) int { return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.movement, b.movement)) })
	return sorted, nil
}

// findOneOffs suggests expenses that are at least a tenth of what is spent in
// an average month, and at least three times the average month of everything
// else in their line. What a person left out stays in the list.
func findOneOffs(rows []*row, n int, out *Proposal) error {
	spent := new(big.Int)
	for _, r := range rows {
		if r.account.Type == ledger.Expense {
			for _, a := range r.all {
				spent.Add(spent, big.NewInt(a.Minor()))
			}
		}
	}
	type sized struct {
		OneOff
		minor int64
	}
	var found []sized
	for _, r := range rows {
		rest := new(big.Int)
		for _, a := range r.rest {
			rest.Add(rest, big.NewInt(a.Minor()))
		}
		for id, o := range r.single {
			amount := r.amounts[id]
			size := big.NewInt(amount.Minor())
			times := func(factor int) *big.Int { return new(big.Int).Mul(size, big.NewInt(int64(factor))) }
			others := new(big.Int).Sub(rest, size)
			large := amount.Sign() > 0 && times(10*n).Cmp(spent) >= 0 && times(n).Cmp(others.Mul(others, big.NewInt(3))) >= 0
			if o.LeftOut || large {
				o.Amount = amount.Decimal()
				found = append(found, sized{*o, amount.Minor()})
			}
		}
	}
	slices.SortFunc(found, func(a, b sized) int {
		return cmp.Or(cmp.Compare(b.minor, a.minor), cmp.Compare(a.Date, b.Date), cmp.Compare(a.TransactionID, b.TransactionID), cmp.Compare(a.CategoryID, b.CategoryID))
	})
	for _, o := range found {
		out.OneOffs = append(out.OneOffs, o.OneOff)
	}
	return nil
}

// average divides by a number of months. It rounds half up, to ten units of
// the currency if tens is set; then something positive never becomes nothing.
func average(sum money.Amount, n int, tens bool) (money.Amount, error) {
	step := big.NewInt(1)
	if tens {
		step.Mul(big.NewInt(rounding), new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(sum.Scale())), nil))
	}
	// round(sum / n / step) * step
	twice := new(big.Int).Mul(step, big.NewInt(int64(2*n)))
	value := new(big.Int).Mul(big.NewInt(sum.Minor()), big.NewInt(2))
	value.Add(value, new(big.Int).Mul(step, big.NewInt(int64(n))))
	value.Div(value, twice)
	if tens && sum.Sign() > 0 && value.Sign() == 0 {
		value.SetInt64(1)
	}
	value.Mul(value, step)
	if !value.IsInt64() || value.Int64() > ledger.MaxMinor {
		return money.Amount{}, ledger.ErrTooLarge
	}
	return money.Restore(value.Int64(), sum.Currency(), sum.Scale())
}

// line is nil if nothing remains to plan.
func (r *row) line(settings Settings, zero money.Amount) (ProposedLine, *Line, error) {
	n := len(settings.Months)
	out := ProposedLine{CategoryID: r.account.ID, Movement: r.movement, LeftOut: r.leftOut.Decimal(), Recurring: []ProposedRepeat{}}
	rest, err := total12(r.rest, settings.Months, zero)
	if err != nil {
		return out, nil, err
	}
	mean, err := average(rest, n, false)
	if err != nil {
		return out, nil, err
	}
	monthly := zero
	if rest.Sign() > 0 {
		if monthly, err = average(rest, n, true); err != nil {
			return out, nil, err
		}
	}
	line := &Line{CategoryID: r.account.ID, Movement: r.movement}
	for i := range line.Amounts {
		line.Amounts[i] = monthly
	}
	if isTwoYears(settings.Months) {
		if err := r.twoYears(settings, zero, &out, line); err != nil {
			return out, nil, err
		}
	}
	for _, repeated := range r.repeats {
		out.Recurring = append(out.Recurring, repeated.ProposedRepeat)
		for i, times := range repeated.due {
			for range times {
				if line.Amounts[i], err = line.Amounts[i].Add(repeated.amount); err != nil {
					return out, nil, err
				}
			}
		}
	}
	whole, err := line.Amounts.Total()
	if err != nil || whole.Sign() <= 0 {
		return out, nil, err
	}
	for _, a := range line.Amounts {
		if a.Minor() > ledger.MaxMinor {
			return out, nil, ledger.ErrTooLarge
		}
		out.Amounts = append(out.Amounts, a.Decimal())
	}
	out.Rest, out.Average, out.Monthly = rest.Decimal(), mean.Decimal(), monthly.Decimal()
	return out, line, nil
}

func isTwoYears(months []string) bool {
	return len(months) == twoYears && slices.Equal(months, monthsFrom(months[0], twoYears))
}

// twoYears adds trend and season.
func (r *row) twoYears(settings Settings, zero money.Amount, out *ProposedLine, line *Line) error {
	before, err := total12(r.all, settings.Months[:Months], zero)
	if err != nil {
		return err
	}
	recent, err := total12(r.all, settings.Months[Months:], zero)
	if err != nil {
		return err
	}
	// A change by less than a tenth says nothing.
	b, a := big.NewInt(before.Minor()), big.NewInt(recent.Minor())
	change := new(big.Int).Abs(new(big.Int).Sub(a, b))
	if b.Sign() > 0 && change.Mul(change, big.NewInt(10)).Cmp(b) >= 0 {
		out.Trend = &Trend{before.Decimal(), recent.Decimal()}
	}
	var years [2][Months]money.Amount
	for i, m := range settings.Months {
		years[i/Months][i%Months] = zero
		if amount, ok := r.rest[m]; ok {
			years[i/Months][i%Months] = amount
		}
	}
	if out.Season = seasonal(years); !out.Season || !slices.Contains(settings.Season, line.key()) {
		return nil
	}
	out.Seasonal = true
	for i, m := range monthsFrom(settings.First, Months) {
		at := slices.IndexFunc(settings.Months[:Months], func(past string) bool { return past[5:] == m[5:] })
		sum, err := years[0][at].Add(years[1][at])
		if err != nil {
			return err
		}
		line.Amounts[i] = zero
		if sum.Sign() > 0 {
			if line.Amounts[i], err = average(sum, 2, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// seasonal says whether two years have the same pattern: a month with at least
// one and a half times the average in both years, and at most a fifth of the
// spending of one year would have to move to get the distribution of the other.
func seasonal(years [2][Months]money.Amount) bool {
	var sums [2]*big.Int
	for y := range years {
		sums[y] = new(big.Int)
		for _, a := range years[y] {
			if a.Sign() < 0 {
				return false
			}
			sums[y].Add(sums[y], big.NewInt(a.Minor()))
		}
		if sums[y].Sign() == 0 {
			return false
		}
	}
	moved, peak := new(big.Int), false
	for m := range Months {
		// Shares of both years with the same denominator
		a := new(big.Int).Mul(big.NewInt(years[0][m].Minor()), sums[1])
		b := new(big.Int).Mul(big.NewInt(years[1][m].Minor()), sums[0])
		moved.Add(moved, new(big.Int).Abs(new(big.Int).Sub(a, b)))
		high := func(y int) bool { // 12 * amount >= 1.5 * sum
			return new(big.Int).Mul(big.NewInt(years[y][m].Minor()), big.NewInt(2*Months)).Cmp(new(big.Int).Mul(sums[y], big.NewInt(3))) >= 0
		}
		peak = peak || high(0) && high(1)
	}
	// Each moved amount counts twice: where it goes away and where it arrives.
	whole := new(big.Int).Mul(sums[0], sums[1])
	return peak && moved.Mul(moved, big.NewInt(5)).Cmp(whole.Mul(whole, big.NewInt(2))) <= 0
}

// Version names a draft as a person saw it.
type Version struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// StartProposed makes a draft of a proposal. The fingerprint is that of the
// proposal the person saw. A draft of the same period is only replaced if it
// is named.
func (s *Service) StartProposed(ctx context.Context, scope space.Scope, operation string, in Settings, fingerprint string, replaces Version) (Revision, error) {
	op, err := ledger.NewOperation(scope, operation, "budget.propose", []any{in, fingerprint, replaces})
	if err != nil {
		return Revision{}, err
	}
	proposal, lines, err := s.propose(ctx, scope, in)
	if err != nil {
		return Revision{}, err
	}
	if len(proposal.Settings.Months) == 0 || len(lines) == 0 {
		return Revision{}, ErrHistory
	}
	if now, err := proposal.Fingerprint(); err != nil {
		return Revision{}, err
	} else if now != fingerprint {
		return Revision{}, ErrChanged
	}
	zero := lines[0].Amounts[0]
	r := Revision{About: About{ID: uuid.NewV7().String(), CreatedBy: scope.PersonID(), CreatedAt: s.now()},
		BudgetID: uuid.NewV7().String(), First: in.First, Currency: zero.Currency(), Scale: zero.Scale(), Lines: lines, Proposal: &proposal}
	categories, err := s.categories(ctx, scope)
	if err != nil {
		return Revision{}, err
	}
	if _, err := total(r, categories); err != nil {
		return Revision{}, err
	}
	id, err := s.store.StartBudget(ctx, scope, op, r, replaces)
	if err != nil {
		return Revision{}, err
	}
	return s.Revision(ctx, scope, id)
}
