// Package export writes the content of one space as CSV files for spreadsheets.
// The format does not depend on the language: semicolons, days such as
// 2026-12-31, and amounts with a decimal point and no other separators.
package export

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"regexp"
	"strings"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// ErrNothing means that the file would be empty.
var ErrNothing = errors.New("there is nothing to export")

// Store keeps the audit trail.
type Store interface {
	// Exported records what a person took out, without its content. The subject
	// is empty or a budget.
	Exported(ctx context.Context, scope space.Scope, action, subject string) error
}

// Service makes the files.
type Service struct {
	store   Store
	ledger  *ledger.Service
	budgets *budget.Service
}

// NewService returns a service.
func NewService(store Store, accounts *ledger.Service, budgets *budget.Service) *Service {
	return &Service{store, accounts, budgets}
}

// formula finds the start of what a spreadsheet could take for a formula. It
// also looks behind separators, because a program may split the file at others
// than those of this package.
var formula = regexp.MustCompile(`(^|[,;|\t\r\n])([\s\p{Z}"]*[=+\-@＝＋－＠])`)

// harmless puts an apostrophe in front of formulas. Every text that a person or
// a bank wrote must go through it.
func harmless(text string) string { return formula.ReplaceAllString(text, "${1}'${2}") }

// amount writes nothing for an amount without a currency.
func amount(a money.Amount) (number, currency string) {
	if a.Currency() == "" {
		return "", ""
	}
	return a.Decimal(), a.Currency()
}

// file collects rows. It starts with a mark that makes Excel read UTF-8.
type file struct {
	bytes.Buffer
	csv  *csv.Writer
	rows int
}

func newFile(titles ...string) (*file, error) {
	f := &file{}
	f.WriteString("\ufeff")
	f.csv = csv.NewWriter(f)
	f.csv.Comma, f.csv.UseCRLF = ';', true
	return f, f.csv.Write(titles)
}

func (f *file) add(cells ...string) error {
	f.rows++
	return f.csv.Write(cells)
}

// finish records the export before anybody gets the content.
func (s *Service) finish(ctx context.Context, scope space.Scope, f *file, action, subject string) ([]byte, error) {
	if f.csv.Flush(); f.csv.Error() != nil {
		return nil, f.csv.Error()
	}
	if f.rows == 0 {
		return nil, ErrNothing
	}
	if err := s.store.Exported(ctx, scope, action, subject); err != nil {
		return nil, err
	}
	return f.Bytes(), nil
}

// names has the accounts and categories of a space.
type names map[string]ledger.Account

func (s *Service) names(ctx context.Context, scope space.Scope) (names, error) {
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	out := names{}
	for _, a := range accounts {
		out[a.ID] = a
	}
	return out, nil
}

func (n names) account(id string) string { return harmless(n[id].Name) }

// category returns the type, the main category and the subcategory.
func (n names) category(id string) (kind, main, sub string) {
	c := n[id]
	if c.ParentID == "" {
		return string(c.Type), harmless(c.Name), ""
	}
	return string(c.Type), n.account(c.ParentID), harmless(c.Name)
}

// Transactions returns everything that counts between two days. Empty days do
// not restrict.
func (s *Service) Transactions(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]byte, error) {
	if !scope.CanAsPerson(space.Post) {
		return nil, space.ErrForbidden
	}
	if from == "" {
		from = "1900-01-01"
	}
	if to == "" {
		to = "9999-12-31"
	}
	f, err := newFile("date", "kind", "account", "other_account", "category_type", "category", "subcategory", "amount", "currency",
		"converted_amount", "converted_currency", "counterparty", "tags", "note", "original_amount", "original_currency", "transaction_id")
	if err != nil {
		return nil, err
	}
	var all names
	err = s.ledger.Effects(ctx, scope, from, to, func(r ledger.Effect) error {
		if all == nil { // after the entries, so that no account is missing
			if all, err = s.names(ctx, scope); err != nil {
				return err
			}
		}
		kind, main, sub := all.category(r.CategoryID)
		number, currency := amount(r.Amount)
		converted, home := amount(r.Converted)
		original, abroad := amount(r.Original)
		return f.add(string(r.Date), string(r.Kind), all.account(r.AccountID), all.account(r.OtherID), kind, main, sub,
			number, currency, converted, home, harmless(r.Labels.Counterparty), harmless(strings.Join(r.Labels.Tags, ", ")),
			harmless(r.Labels.Note), original, abroad, r.TransactionID)
	})
	if err != nil {
		return nil, err
	}
	return s.finish(ctx, scope, f, "transactions.exported", "")
}

// Budget returns one revision with the planned and actual values of its twelve
// months. What has no exchange rate gets rows in its own currency.
func (s *Service) Budget(ctx context.Context, scope space.Scope, id string) ([]byte, error) {
	if !scope.CanAsPerson(space.Post) {
		return nil, space.ErrForbidden
	}
	months, err := s.budgets.Months(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	all, err := s.names(ctx, scope)
	if err != nil {
		return nil, err
	}
	f, err := newFile("month", "status", "type", "category", "subcategory", "planned", "actual", "difference", "currency")
	if err != nil {
		return nil, err
	}
	for _, m := range months {
		for _, row := range m.Rows {
			v := row.Month
			status := "budgeted"
			if !row.Budgeted {
				if v.Actual.Sign() == 0 {
					continue // happened in an earlier month
				}
				status = "not_budgeted"
			}
			kind, main, sub := string(row.Movement), "", ""
			if kind == "" {
				kind, main, sub = all.category(row.CategoryID)
			}
			if err := f.add(m.Month, status, kind, main, sub, v.Planned.Decimal(), v.Actual.Decimal(), v.Difference.Decimal(), m.Currency); err != nil {
				return nil, err
			}
		}
		for _, missing := range m.Missing {
			for _, sum := range []struct {
				kind   string
				amount money.Amount
			}{{"income", missing.Month.Income}, {"expense", missing.Month.Expenses}, {"sent", missing.Month.Sent}, {"received", missing.Month.Received}} {
				if sum.amount.Sign() == 0 {
					continue
				}
				if err := f.add(m.Month, "no_rate", sum.kind, "", "", "", sum.amount.Decimal(), "", missing.Currency); err != nil {
					return nil, err
				}
			}
		}
	}
	return s.finish(ctx, scope, f, "budget.exported", id)
}
