package ledger

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const (
	maxRules         = 200
	maxPatternLength = 100
	// maxCategorized is how many transactions one command can change.
	maxCategorized = 200
)

var (
	ErrRule      = errors.New("a rule needs a condition, a result and valid patterns and amounts")
	ErrNoRule    = errors.New("no such rule")
	ErrRulesFull = errors.New("the space has the most rules possible")
)

// Rule suggests something for payments that fit all its conditions. Empty
// conditions do not restrict.
type Rule struct {
	ID      string
	Enabled bool
	// Patterns are plain text that has to occur in this order; * stands for
	// anything. Upper and lower case are the same.
	Counterparty string
	// Text can be anywhere in what the bank wrote.
	Text      string
	Min, Max  money.Amount // size of the amount; without a currency if there is no limit
	AccountID string
	// CategoryID also decides whether the rule is for expenses or income.
	CategoryID      string
	SetCounterparty string
	Tags            []string
	Version         int64
	ChangedBy       string // login name, when read
	ChangedAt       time.Time
}

// RuleInput is what a person enters.
type RuleInput struct {
	Enabled         bool     `json:"enabled"`
	Counterparty    string   `json:"counterparty"`
	Text            string   `json:"text"`
	Min             string   `json:"min"`
	Max             string   `json:"max"`
	Currency        string   `json:"currency"` // of the limits
	AccountID       string   `json:"account_id"`
	CategoryID      string   `json:"category_id"`
	SetCounterparty string   `json:"set_counterparty"`
	Tags            []string `json:"tags"`
}

func plain(text string) string { return strings.Join(strings.Fields(Fold(text)), " ") }

func pieces(pattern string) []string {
	return slices.DeleteFunc(strings.Split(plain(pattern), "*"), func(p string) bool { return strings.TrimSpace(p) == "" })
}

// occurs looks for the pieces in this order. The earliest place of each leaves
// the most room for the next, so there is nothing to try again.
func occurs(pieces []string, text string) bool {
	for _, p := range pieces {
		i := strings.Index(text, p)
		if i < 0 {
			return false
		}
		text = text[i+len(p):]
	}
	return true
}

func (s *Service) rule(ctx context.Context, scope space.Scope, in RuleInput) (Rule, error) {
	r := Rule{Enabled: in.Enabled, Counterparty: strings.TrimSpace(in.Counterparty), Text: strings.TrimSpace(in.Text),
		AccountID: in.AccountID, CategoryID: in.CategoryID}
	for _, p := range []string{r.Counterparty, r.Text} {
		if !utf8.ValidString(p) || utf8.RuneCountInString(p) > maxPatternLength || strings.ContainsFunc(p, unicode.IsControl) ||
			p != "" && len(pieces(p)) == 0 {
			return Rule{}, ErrRule
		}
	}
	labels, err := LabelInput{Counterparty: in.SetCounterparty, Tags: in.Tags}.labels()
	if err != nil {
		return Rule{}, err
	}
	r.SetCounterparty, r.Tags = labels.Counterparty, labels.Tags
	for _, limit := range []struct {
		text string
		to   *money.Amount
	}{{in.Min, &r.Min}, {in.Max, &r.Max}} {
		if limit.text == "" {
			continue
		}
		if *limit.to, err = money.Parse(limit.text, in.Currency); err != nil {
			return Rule{}, err
		}
		if limit.to.Sign() < 0 || limit.to.Minor() > MaxMinor {
			return Rule{}, ErrRule
		}
	}
	if in.Min != "" && in.Max != "" && r.Min.Minor() > r.Max.Minor() ||
		r.Counterparty == "" && r.Text == "" && r.AccountID == "" && in.Min == "" && in.Max == "" ||
		r.CategoryID == "" && labels.empty() {
		return Rule{}, ErrRule
	}
	if r.AccountID != "" {
		a, err := s.store.Account(ctx, scope, r.AccountID)
		if err != nil {
			return Rule{}, err
		}
		if !a.holdsMoney() {
			return Rule{}, ErrAccount
		}
	}
	if r.CategoryID != "" {
		a, err := s.store.Account(ctx, scope, r.CategoryID)
		if err != nil {
			return Rule{}, err
		}
		if a.Kind != Category || a.Uncategorized {
			return Rule{}, ErrAccount
		}
	}
	return r, nil
}

// Rules returns all rules in the order in which they count.
func (s *Service) Rules(ctx context.Context, scope space.Scope) ([]Rule, error) {
	return s.store.Rules(ctx, scope)
}

// AddRule puts a new rule before all others, so that it has an effect.
func (s *Service) AddRule(ctx context.Context, scope space.Scope, operation string, in RuleInput) (id string, err error) {
	if !scope.CanAsPerson(space.Post) {
		return "", space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "rule.add", in)
	if err != nil {
		return "", err
	}
	r, err := s.rule(ctx, scope, in)
	if err != nil {
		return "", err
	}
	r.ID = uuid.NewV7().String()
	return s.store.AddRule(ctx, scope, op, r, maxRules)
}

// ChangeRule returns ErrConflict if version is no longer the current one. What
// is already booked does not change.
func (s *Service) ChangeRule(ctx context.Context, scope space.Scope, id string, version int64, in RuleInput) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	r, err := s.rule(ctx, scope, in)
	if err != nil {
		return err
	}
	r.ID, r.Version = id, version
	return s.store.ChangeRule(ctx, scope, r)
}

func (s *Service) DeleteRule(ctx context.Context, scope space.Scope, id string, version int64) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.DeleteRule(ctx, scope, id, version)
}

// OrderRules needs the IDs of all rules.
func (s *Service) OrderRules(ctx context.Context, scope space.Scope, ids []string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.OrderRules(ctx, scope, ids)
}

// Frequency is how often a counterparty had a category.
type Frequency struct {
	Counterparty string // folded
	CategoryID   string
	Count        int
}

// Suggestion is what is proposed for a payment, and why.
type Suggestion struct {
	// RuleID is that of the first rule that fits, if there is one. Others fit,
	// too, but come later.
	RuleID       string
	Others       []string
	Counterparty string
	Tags         []string

	CategoryID string
	// ByRule: otherwise the category was the most frequent one of the
	// counterparty, Count times out of Total.
	ByRule       bool
	Count, Total int
}

// payment is what rules look at.
type payment struct {
	accountID    string
	amount       money.Amount // change of the account
	counterparty string
	texts        []string
}

type compiledRule struct {
	Rule
	counterparty, text []string
}

type suggester struct {
	rules      []compiledRule
	categories map[string]Account // that can be used
	frequent   map[string][]Frequency
}

func newSuggester(rules []Rule, frequencies []Frequency, accounts []Account) suggester {
	s := suggester{categories: map[string]Account{}, frequent: map[string][]Frequency{}}
	types := map[string]Type{}
	for _, a := range accounts {
		if a.Kind != Category || a.Uncategorized {
			continue
		}
		types[a.ID] = a.Type
		if !a.Closed {
			s.categories[a.ID] = a
		}
	}
	for _, r := range rules {
		if r.Enabled {
			s.rules = append(s.rules, compiledRule{r, pieces(r.Counterparty), pieces(r.Text)})
		}
	}
	for _, f := range frequencies {
		if _, ok := s.categories[f.CategoryID]; ok {
			key := f.Counterparty + "\n" + string(types[f.CategoryID])
			s.frequent[key] = append(s.frequent[key], f)
		}
	}
	return s
}

func (r compiledRule) fits(p payment, counterparty string, texts []string) bool {
	size := p.amount.Minor()
	if size < 0 {
		size = -size
	}
	for _, limit := range []money.Amount{r.Min, r.Max} {
		if limit.Currency() != "" && limit.Currency() != p.amount.Currency() {
			return false
		}
	}
	return (r.AccountID == "" || r.AccountID == p.accountID) &&
		(r.Min.Currency() == "" || size >= r.Min.Minor()) && (r.Max.Currency() == "" || size <= r.Max.Minor()) &&
		(len(r.counterparty) == 0 || occurs(r.counterparty, counterparty)) &&
		(len(r.text) == 0 || slices.ContainsFunc(texts, func(t string) bool { return occurs(r.text, t) }))
}

// suggest returns nil if nothing fits.
func (s suggester) suggest(p payment) *Suggestion {
	kind := Expense
	if p.amount.Sign() > 0 {
		kind = Income
	}
	counterparty := plain(p.counterparty)
	texts := []string{counterparty}
	for _, t := range p.texts {
		texts = append(texts, plain(t))
	}
	var out Suggestion
	for _, r := range s.rules {
		category, usable := s.categories[r.CategoryID]
		if usable && category.Type != kind || !r.fits(p, counterparty, texts) {
			continue
		}
		if out.RuleID != "" {
			out.Others = append(out.Others, r.ID)
			continue
		}
		out.RuleID, out.Counterparty, out.Tags = r.ID, r.SetCounterparty, r.Tags
		if usable {
			out.CategoryID, out.ByRule = r.CategoryID, true
		}
	}
	if out.CategoryID == "" {
		name := out.Counterparty
		if name == "" {
			name = p.counterparty
		}
		best, tie := Frequency{}, false
		for _, f := range s.frequent[counterpartyKey(name)+"\n"+string(kind)] {
			out.Total += f.Count
			if f.Count >= best.Count {
				best, tie = f, f.Count == best.Count
			}
		}
		if best.Count > 0 && !tie { // equally often proves nothing
			out.CategoryID, out.Count = best.CategoryID, best.Count
		} else {
			out.Total = 0
		}
	}
	if out.RuleID == "" && out.CategoryID == "" {
		return nil
	}
	return &out
}

// shortened is a counterparty as a label; banks can write longer names.
func shortened(name string) string {
	r := []rune(name)
	return strings.TrimSpace(string(r[:min(len(r), maxLabelLength)]))
}

// counterpartyKey is how the names of labels are compared.
func counterpartyKey(name string) string { return Fold(shortened(name)) }

// CounterpartyKeys are the names whose frequencies suggestions can need.
func CounterpartyKeys(rules []Rule, names []string) []string {
	keys := map[string]bool{}
	for _, r := range rules {
		keys[counterpartyKey(r.SetCounterparty)] = true
	}
	for _, n := range names {
		keys[counterpartyKey(n)] = true
	}
	delete(keys, "")
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// AcceptSuggestions chooses the most frequent category for all rows of a draft
// that will be booked or are undecided, and for which neither a person nor a
// rule chose one. See draft for token.
func (s *Service) AcceptSuggestions(ctx context.Context, scope space.Scope, id, token string) (Review, error) {
	if !scope.Can(space.Prepare) {
		return Review{}, space.ErrForbidden
	}
	review, err := s.draft(ctx, scope, id, token)
	if err != nil {
		return Review{}, err
	}
	choices := []Choice{}
	for _, r := range review.Rows {
		if !r.Acceptable() {
			continue
		}
		c := r.Choice
		c.Number, c.CategoryID, c.CategoryChosen = r.Number, r.Suggestion.CategoryID, true
		choices = append(choices, c)
	}
	if len(choices) == 0 {
		return review, nil
	}
	if err := s.store.SaveChoices(ctx, scope, id, review.Version, choices); err != nil {
		return Review{}, err
	}
	return s.Import(ctx, scope, id)
}

// Acceptable says whether a person can accept a category that only the
// statistics suggest.
func (r ReviewedRow) Acceptable() bool {
	return r.Suggestion != nil && !r.Suggestion.ByRule && r.Suggestion.CategoryID != "" && !r.Choice.CategoryChosen &&
		(r.Action == BookRow || r.Action == "") && r.Choice.TransferAccountID == ""
}

// Category is what the row is booked with: the choice of a person, or that of
// a rule.
func (r ReviewedRow) Category() string {
	switch {
	case r.Choice.CategoryChosen:
		return r.Choice.CategoryID
	case r.Suggestion != nil && r.Suggestion.ByRule && r.Choice.TransferAccountID == "":
		return r.Suggestion.CategoryID
	}
	return ""
}

// InboxItem is a booked transaction with a part that has no category.
type InboxItem struct {
	Transaction
	Suggestion *Suggestion
}

// Inbox lists expenses and income without a category, newest first. A page can
// be empty although more follow; next is nil at the end.
func (s *Service) Inbox(ctx context.Context, scope space.Scope, after *Cursor) (items []InboxItem, next *Cursor, err error) {
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	f := Filter{From: "0000-00-00", To: "9999-99-99"}
	for _, a := range accounts {
		if a.Uncategorized {
			f.CategoryIDs = append(f.CategoryIDs, a.ID)
		}
	}
	if len(f.CategoryIDs) == 0 {
		return nil, nil, nil
	}
	entries, err := s.store.Search(ctx, scope, f, after, pageSize+1)
	if err != nil {
		return nil, nil, err
	}
	if len(entries) > pageSize {
		entries = entries[:pageSize]
		last := entries[pageSize-1]
		next = &Cursor{last.Date, last.TransactionID}
	}
	// A refund follows its expense and cannot have another category.
	entries = slices.DeleteFunc(entries, func(e Entry) bool { return e.Kind != Spending && e.Kind != Earning })
	rules, err := s.store.Rules(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Labels.Counterparty)
	}
	frequencies, err := s.store.Frequencies(ctx, scope, CounterpartyKeys(rules, names))
	if err != nil {
		return nil, nil, err
	}
	suggester := newSuggester(rules, frequencies, accounts)
	for _, e := range entries {
		items = append(items, InboxItem{e.view(), suggester.suggest(payment{e.Postings[0].AccountID, e.Postings[0].Amount,
			e.Labels.Counterparty, []string{e.Labels.Note}})})
	}
	return items, next, nil
}

// Categorized is a category that a person chose for a transaction of the inbox.
type Categorized struct {
	TransactionID string `json:"transaction_id"`
	Version       string `json:"version"`
	CategoryID    string `json:"category_id"`
}

// Categorize gives transactions a category in place of "Not categorized", or
// changes none of them. Like every correction, this adds a version. If one is
// no longer current, the result is ErrReversed.
func (s *Service) Categorize(ctx context.Context, scope space.Scope, operation string, choices []Categorized) error {
	if !scope.Can(space.Post) {
		return space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "inbox.categorize", choices)
	if err != nil {
		return err
	}
	change, err := s.categorizing(ctx, scope, choices)
	if err != nil {
		return err
	}
	if scope.AgentID() != "" {
		entries, err := s.categorized(ctx, scope, choices, change)
		if err != nil {
			return err
		}
		if err := s.limit(ctx, scope, &op, entries...); err != nil {
			return err
		}
	}
	return s.store.Categorize(ctx, scope, op, choices, change)
}

// changeFunc makes the reversal and the new version of a transaction that gets
// a category.
type changeFunc = func(old Entry, categoryID string) (reversal, next Entry, err error)

// categorizing checks the choices and returns how each transaction changes.
func (s *Service) categorizing(ctx context.Context, scope space.Scope, choices []Categorized) (changeFunc, error) {
	if len(choices) == 0 || len(choices) > maxCategorized {
		return nil, ErrTransaction
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	byID := map[string]Account{}
	for _, a := range accounts {
		byID[a.ID] = a
	}
	seen := map[string]bool{}
	for _, c := range choices {
		a, ok := byID[c.CategoryID]
		if !ok || a.Kind != Category {
			return nil, ErrAccount
		}
		if a.Uncategorized || seen[c.TransactionID] {
			return nil, ErrTransaction
		}
		seen[c.TransactionID] = true
	}
	return func(old Entry, categoryID string) (reversal, next Entry, err error) {
		next = Entry{Kind: old.Kind, TransactionID: old.TransactionID, Original: old.Original, Draft: Draft{Date: old.Date}}
		if next.Kind != Spending && next.Kind != Earning {
			return reversal, next, ErrTransaction
		}
		found, at := false, -1
		for _, p := range old.Postings {
			if byID[p.AccountID].Uncategorized {
				if byID[p.AccountID].Type != byID[categoryID].Type {
					return reversal, next, ErrTransaction
				}
				p.AccountID, found = categoryID, true
			}
			if p.AccountID == categoryID {
				if at >= 0 { // another part has this category already
					if next.Postings[at].Amount, err = next.Postings[at].Amount.Add(p.Amount); err != nil {
						return reversal, next, err
					}
					continue
				}
				at = len(next.Postings)
			}
			next.Postings = append(next.Postings, p)
		}
		if !found {
			return reversal, next, ErrReversed // somebody chose one already
		}
		return s.stamp(scope, old.opposite()), s.stamp(scope, next), next.validate()
	}, nil
}

// categorized returns the entries a categorization writes. The versions are
// fixed, so they are those the store will write; it refuses them if a version
// is no longer current.
func (s *Service) categorized(ctx context.Context, scope space.Scope, choices []Categorized, change changeFunc) ([]Entry, error) {
	var entries []Entry
	for _, c := range choices {
		old, err := s.version(ctx, scope, c.TransactionID, c.Version)
		if err != nil {
			return nil, err
		}
		reversal, next, err := change(old, c.CategoryID)
		if err != nil {
			return nil, err
		}
		entries = append(entries, reversal, next)
	}
	return entries, nil
}
