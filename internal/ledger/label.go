package ledger

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const (
	maxNoteLength  = 500
	maxLabelLength = 64
	maxTags        = 10
	maxQueryLength = 100
)

var (
	ErrLabels = errors.New("a note has at most 500 characters, a counterparty or tag 64, and there are at most 10 tags")
	ErrFilter = errors.New("the search needs valid days, amounts and at most 100 characters")
)

// Labels describe a transaction without changing what it books.
type Labels struct {
	// Revision counts the changes; it is 0 if there never were labels.
	Revision     int64
	Note         string
	Counterparty string
	Tags         []string
}

// LabelInput is what a person enters.
type LabelInput struct {
	Note         string   `json:"note"`
	Counterparty string   `json:"counterparty"`
	Tags         []string `json:"tags"`
}

// LabelChange is one revision.
type LabelChange struct {
	Labels
	By string
	At time.Time
}

// LabelNames are those used so far in a space.
type LabelNames struct{ Counterparties, Tags []string }

// Fold makes texts comparable that differ only in upper and lower case.
func Fold(text string) string { return strings.ToLower(text) }

func (in LabelInput) labels() (Labels, error) {
	out := Labels{Note: strings.TrimSpace(strings.ReplaceAll(in.Note, "\r\n", "\n")), Counterparty: strings.TrimSpace(in.Counterparty)}
	valid := func(text string, limit int, allowed string) bool {
		return utf8.ValidString(text) && utf8.RuneCountInString(text) <= limit &&
			!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune(allowed, r) })
	}
	if !valid(out.Note, maxNoteLength, "\n\t") || !valid(out.Counterparty, maxLabelLength, "") {
		return Labels{}, ErrLabels
	}
	for _, tag := range in.Tags {
		tag = strings.TrimSpace(tag)
		// The interface separates tags by commas.
		if tag == "" || !valid(tag, maxLabelLength, "") || strings.Contains(tag, ",") {
			return Labels{}, ErrLabels
		}
		if !slices.ContainsFunc(out.Tags, func(t string) bool { return Fold(t) == Fold(tag) }) {
			out.Tags = append(out.Tags, tag)
		}
	}
	if len(out.Tags) > maxTags {
		return Labels{}, ErrLabels
	}
	slices.Sort(out.Tags)
	return out, nil
}

func (l Labels) empty() bool { return l.Note == "" && l.Counterparty == "" && len(l.Tags) == 0 }

// SetLabels replaces the labels of a transaction. revision is the one that the
// person saw; if it is no longer the last one, the result is ErrConflict.
func (s *Service) SetLabels(ctx context.Context, scope space.Scope, operation, id string, revision int64, in LabelInput) (History, error) {
	if !scope.CanAsPerson(space.Post) {
		return History{}, space.ErrForbidden
	}
	l, err := in.labels()
	if err != nil {
		return History{}, err
	}
	op, err := NewOperation(scope, operation, "transaction.label", []any{id, revision, in})
	if err != nil {
		return History{}, err
	}
	l.Revision = revision + 1
	if err := s.store.SetLabels(ctx, scope, op, id, l); err != nil {
		return History{}, err
	}
	return s.Transaction(ctx, scope, id)
}

// LabelNames returns what was used before, as suggestions.
func (s *Service) LabelNames(ctx context.Context, scope space.Scope) (LabelNames, error) {
	return s.store.LabelNames(ctx, scope)
}

// Query is what a person searches for. Empty fields do not restrict.
type Query struct {
	// Text is part of a note, counterparty, tag, account or category.
	Text         string
	From, To     Date
	Min, Max     string // decimal amounts without sign, in any currency
	AccountID    string
	CategoryID   string // with its subcategories
	Counterparty string
	Tag          string
}

// Filter is a checked Query for the store.
type Filter struct {
	Text string // folded
	// Named are the accounts and categories with the text in their name.
	Named             []string
	From, To          Date
	Amounts           []AmountRange // nil: any amount
	AccountID         string
	CategoryIDs       []string // nil: any category
	Counterparty, Tag string   // folded
}

// AmountRange limits the size of amounts in currencies with the same scale.
type AmountRange struct {
	Scale    int
	Min, Max int64 // minor units
}

// bound reads a limit. A currency may have fewer decimals than the limit, so
// the lower one is rounded up and the upper one down.
func bound(text string, zero money.Amount, up bool) (int64, error) {
	a, err := money.Parse(text, zero.Currency())
	var extra int64
	if errors.Is(err, money.ErrPrecision) { // so there are more decimals
		whole, fraction, _ := strings.Cut(text, ".")
		if up && strings.Trim(fraction[zero.Scale():], "0") != "" {
			extra = 1
		}
		a, err = money.Parse(strings.TrimSuffix(whole+"."+fraction[:zero.Scale()], "."), zero.Currency())
	}
	if err != nil || a.Sign() < 0 || a.Minor() > MaxMinor {
		return 0, ErrFilter
	}
	return a.Minor() + extra, nil
}

func (s *Service) filter(ctx context.Context, scope space.Scope, q Query) (Filter, error) {
	text := strings.TrimSpace(q.Text)
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxQueryLength || strings.ContainsFunc(text, unicode.IsControl) {
		return Filter{}, ErrFilter
	}
	f := Filter{Text: Fold(text), From: "0000-00-00", To: "9999-99-99", AccountID: q.AccountID,
		Counterparty: Fold(strings.TrimSpace(q.Counterparty)), Tag: Fold(strings.TrimSpace(q.Tag))}
	for _, d := range []struct {
		from Date
		to   *Date
	}{{q.From, &f.From}, {q.To, &f.To}} {
		if d.from == "" {
			continue
		}
		if _, err := ParseDate(string(d.from)); err != nil {
			return Filter{}, err
		}
		*d.to = d.from
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return Filter{}, err
	}
	currencies := map[string]bool{}
	accountFound, categoryFound := q.AccountID == "", q.CategoryID == ""
	for _, a := range accounts {
		if f.Text != "" && strings.Contains(Fold(a.Name), f.Text) {
			f.Named = append(f.Named, a.ID)
		}
		if a.holdsMoney() {
			currencies[a.Currency] = true
			accountFound = accountFound || a.ID == q.AccountID
		}
		if a.Kind == Category && q.CategoryID != "" && (a.ID == q.CategoryID || a.ParentID == q.CategoryID) {
			f.CategoryIDs = append(f.CategoryIDs, a.ID)
			categoryFound = categoryFound || a.ID == q.CategoryID
		}
	}
	if !accountFound || !categoryFound {
		return Filter{}, ErrAccount
	}
	if q.Min == "" && q.Max == "" {
		return f, nil
	}
	if len(currencies) == 0 {
		currencies["CHF"] = true // to check the limits
	}
	for _, currency := range slices.Sorted(maps.Keys(currencies)) {
		zero, err := money.New(0, currency)
		if err != nil {
			return Filter{}, err
		}
		if slices.ContainsFunc(f.Amounts, func(r AmountRange) bool { return r.Scale == zero.Scale() }) {
			continue
		}
		r := AmountRange{Scale: zero.Scale(), Max: MaxMinor}
		if q.Min != "" {
			if r.Min, err = bound(q.Min, zero, true); err != nil {
				return Filter{}, err
			}
		}
		if q.Max != "" {
			if r.Max, err = bound(q.Max, zero, false); err != nil {
				return Filter{}, err
			}
		}
		f.Amounts = append(f.Amounts, r)
	}
	return f, nil
}

// Search lists current transactions of the space, newest first, starting after
// a cursor if there is one. next is nil at the end.
func (s *Service) Search(ctx context.Context, scope space.Scope, q Query, after *Cursor) (found []Transaction, next *Cursor, err error) {
	f, err := s.filter(ctx, scope, q)
	if err != nil {
		return nil, nil, err
	}
	entries, err := s.store.Search(ctx, scope, f, after, pageSize+1)
	if err != nil {
		return nil, nil, err
	}
	for i, e := range entries {
		if i == pageSize {
			last := found[i-1]
			return found, &Cursor{last.Date, last.ID}, nil
		}
		found = append(found, e.view())
	}
	return found, nil, nil
}
