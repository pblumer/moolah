package sqlite

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
)

func TestLabels(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Expense, "")
	in := spend(bank, "2026-01-05", food, "12.50")
	plain := b.record(t, in)
	if plain.Labels.Revision != 0 || len(plain.LabelChanges) != 0 {
		t.Errorf("labels without any: %+v", plain)
	}
	in.Labels = &ledger.LabelInput{Note: "  Birthday\r\ncake ", Counterparty: " Bäckerei ", Tags: []string{"Party", "family", "PARTY"}}
	h := b.record(t, in)
	first := ledger.Labels{Revision: 1, Note: "Birthday\ncake", Counterparty: "Bäckerei", Tags: []string{"family", "Party"}}
	if !reflect.DeepEqual(h.Labels, first) {
		t.Errorf("got %+v", h.Labels)
	}

	operation := uuid.New().String()
	change := ledger.LabelInput{Note: "Cake", Counterparty: "bäckerei"}
	for range 2 { // repeating the command changes nothing
		h, err := b.SetLabels(t.Context(), b.scope, operation, h.ID, 1, change)
		if err != nil {
			t.Fatal(err)
		}
		second := ledger.Labels{Revision: 2, Note: "Cake", Counterparty: "Bäckerei", Tags: []string{}}
		if !reflect.DeepEqual(h.Labels, second) || len(h.LabelChanges) != 2 || !reflect.DeepEqual(h.LabelChanges[0].Labels, first) || h.LabelChanges[1].By != "anna" {
			t.Errorf("got %+v", h)
		}
		if len(h.Versions) != 1 {
			t.Error("a change of labels must not reverse anything")
		}
	}
	if _, err := b.SetLabels(t.Context(), b.scope, uuid.New().String(), h.ID, 1, change); !errors.Is(err, ledger.ErrConflict) {
		t.Errorf("outdated revision: %v", err)
	}
	// A correction keeps the labels and cannot change them.
	in.Labels, in.Parts = nil, []ledger.InputPart{{CategoryID: food, Amount: "13"}}
	corrected, err := b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, h.Version, in)
	if err != nil || corrected.Labels.Note != "Cake" {
		t.Errorf("after a correction: %+v, %v", corrected.Labels, err)
	}
	in.Labels = &ledger.LabelInput{}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, corrected.Version, in); !errors.Is(err, ledger.ErrTransaction) {
		t.Errorf("labels in a correction: %v", err)
	}
	if items := b.list(t, bank, false); items[0].Labels.Note != "Cake" {
		t.Errorf("list: %+v", items[0])
	}
	if names, err := b.LabelNames(t.Context(), b.scope); err != nil || !slices.Equal(names.Counterparties, []string{"Bäckerei"}) || !slices.Equal(names.Tags, []string{"family", "Party"}) {
		t.Errorf("names: %v, %v", names, err)
	}

	for name, bad := range map[string]ledger.LabelInput{
		"long note": {Note: strings.Repeat("ü", 501)}, "long name": {Counterparty: strings.Repeat("x", 65)}, "control": {Counterparty: "a\nb"},
		"empty tag": {Tags: []string{" "}}, "comma": {Tags: []string{"a,b"}}, "not UTF-8": {Note: "\xff"},
		"many tags": {Tags: strings.Split("a b c d e f g h i j k", " ")},
	} {
		if _, err := b.SetLabels(t.Context(), b.scope, uuid.New().String(), h.ID, 2, bad); !errors.Is(err, ledger.ErrLabels) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Names and labels belong to one space.
	other := newBook(t, s, "ben")
	if _, err := other.SetLabels(t.Context(), other.scope, uuid.New().String(), h.ID, 2, change); !errors.Is(err, ledger.ErrNotFound) {
		t.Errorf("other space: %v", err)
	}
	if names, err := other.LabelNames(t.Context(), other.scope); err != nil || len(names.Counterparties)+len(names.Tags) != 0 {
		t.Errorf("other space sees %v, %v", names, err)
	}
	for _, statement := range []string{
		"UPDATE label SET note = 'x'", "DELETE FROM label", "DELETE FROM label_tag", "UPDATE label_tag SET revision = 9",
		"UPDATE label_name SET name = 'x'", "DELETE FROM label_name",
		"INSERT INTO label_tag SELECT transaction_id, 2, tag_id, space_id FROM label_tag",
		"INSERT INTO label SELECT transaction_id, 4, space_id, note, counterparty_id, search, created_by, created_at FROM label WHERE revision = 2",
		"INSERT INTO label SELECT transaction_id, 3, '" + other.scope.SpaceID() + "', note, NULL, search, created_by, created_at FROM label WHERE revision = 2",
		"INSERT INTO label SELECT transaction_id, 3, space_id, note, (SELECT id FROM label_name WHERE kind = 'tag'), search, created_by, created_at FROM label WHERE revision = 2",
	} {
		if _, err := s.db.Exec(statement); err == nil {
			t.Errorf("allowed: %s", statement)
		}
	}
}

// TestLabelsOfMovements: the other space must not learn the note.
func TestLabelsOfMovements(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	in := h.both("100")
	in.Labels = &ledger.LabelInput{Note: "secret"}
	own := h.private.record(t, in)
	other, err := h.shared.Transaction(t.Context(), h.shared.scope, own.Other.TransactionID)
	if err != nil || own.Labels.Note != "secret" || other.Labels.Revision != 0 || len(other.LabelChanges) != 0 {
		t.Errorf("%+v, %v", other, err)
	}
	if found, _, err := h.shared.Search(t.Context(), h.shared.scope, ledger.Query{Text: "secret"}, nil); err != nil || len(found) != 0 {
		t.Errorf("found %v, %v", found, err)
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	if err := b.AddStarterCategories(t.Context(), b.scope, "en"); err != nil {
		t.Fatal(err)
	}
	bank, yen := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "JPY")
	parent := b.account(t, ledger.Expense, "")
	child, err := b.CreateCategory(t.Context(), b.scope, uuid.New().String(), ledger.Expense, "Züge", parent)
	if err != nil {
		t.Fatal(err)
	}
	labeled := func(in ledger.Input, note, counterparty string, tags ...string) string {
		in.Labels = &ledger.LabelInput{Note: note, Counterparty: counterparty, Tags: tags}
		return b.record(t, in).ID
	}
	ids := map[string]string{
		labeled(spend(bank, "2026-01-01", parent, "10.00"), "100% ÖPFEL", "Migros", "food"):                                                                                                            "apples",
		labeled(spend(bank, "2026-01-02", child.ID, "20.05"), "", "SBB", "trip", "work"):                                                                                                               "train",
		labeled(spend(yen, "2026-01-03", parent, "20"), "ramen", "", "trip"):                                                                                                                           "ramen",
		labeled(ledger.Input{Kind: ledger.Earning, Date: "2026-01-04", AccountID: bank, Parts: []ledger.InputPart{{CategoryID: b.account(t, ledger.Income, ""), Amount: "5000"}}}, "wage", "Work Ltd"): "wage",
	}
	// Only the last version and the last labels count.
	old := b.record(t, spend(bank, "2026-01-05", parent, "77"))
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), old.ID, old.Version, spend(bank, "2026-02-05", parent, "88")); err != nil {
		t.Fatal(err)
	}
	ids[old.ID] = "corrected"
	for i, note := range []string{"before", "after"} {
		if _, err := b.SetLabels(t.Context(), b.scope, uuid.New().String(), old.ID, int64(i), ledger.LabelInput{Note: note, Tags: []string{note}}); err != nil {
			t.Fatal(err)
		}
	}
	gone := b.record(t, spend(bank, "2026-01-06", parent, "99"))
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), gone.ID, gone.Version); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		query ledger.Query
		want  string
	}{
		{ledger.Query{}, "corrected wage ramen train apples"},
		{ledger.Query{Text: " öpfel "}, "apples"},
		{ledger.Query{Text: "100%"}, "apples"},
		{ledger.Query{Text: "_"}, ""},
		{ledger.Query{Text: "züge"}, "train"}, // name of the category
		{ledger.Query{Text: "work"}, "wage train"},
		{ledger.Query{Text: "before"}, ""},
		{ledger.Query{Tag: "before"}, ""},
		{ledger.Query{Text: "after"}, "corrected"},
		{ledger.Query{Tag: "TRIP"}, "ramen train"},
		{ledger.Query{Tag: "tri"}, ""},
		{ledger.Query{Counterparty: "sbb"}, "train"},
		{ledger.Query{From: "2026-01-02", To: "2026-01-03"}, "ramen train"},
		{ledger.Query{Min: "77", Max: "77"}, ""},
		{ledger.Query{Min: "88", Max: "88"}, "corrected"},
		{ledger.Query{Min: "20", Max: "20.04"}, "ramen"},
		{ledger.Query{Min: "19.999", Max: "20.0500"}, "ramen train"},
		{ledger.Query{Min: "20.001", Max: "20.9"}, "train"}, // no yen between
		{ledger.Query{AccountID: yen}, "ramen"},
		{ledger.Query{CategoryID: parent, To: "2026-01-31"}, "ramen train apples"}, // with its subcategory
		{ledger.Query{CategoryID: child.ID}, "train"},
		{ledger.Query{CategoryID: parent, Tag: "trip", AccountID: bank}, "train"},
	} {
		found, next, err := b.Search(t.Context(), b.scope, c.query, nil)
		if err != nil || next != nil {
			t.Fatal(c.query, err, next)
		}
		var got []string
		for _, one := range found {
			got = append(got, ids[one.ID])
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%+v: got %v, want %s", c.query, got, c.want)
		}
	}

	other := newBook(t, s, "ben")
	foreign := other.account(t, ledger.Asset, "CHF")
	if found, _, err := other.Search(t.Context(), other.scope, ledger.Query{}, nil); err != nil || len(found) != 0 {
		t.Errorf("another space sees %v, %v", found, err)
	}
	for _, c := range []struct {
		query ledger.Query
		want  error
	}{
		{ledger.Query{AccountID: foreign}, ledger.ErrAccount},
		{ledger.Query{CategoryID: foreign}, ledger.ErrAccount},
		{ledger.Query{AccountID: parent}, ledger.ErrAccount},
		{ledger.Query{From: "2026-02-30"}, ledger.ErrDate},
		{ledger.Query{Min: "-1"}, ledger.ErrFilter},
		{ledger.Query{Max: "1,5"}, ledger.ErrFilter},
		{ledger.Query{Max: "99999999999999999999"}, ledger.ErrFilter},
		{ledger.Query{Text: strings.Repeat("x", 101)}, ledger.ErrFilter},
	} {
		if _, _, err := b.Search(t.Context(), b.scope, c.query, nil); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, want %v", c.query, err, c.want)
		}
	}
}

// TestSearchPages goes through more results than one page has.
func TestSearchPages(t *testing.T) {
	t.Parallel()
	s := newVolumeStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Expense, "")
	for i := range 205 {
		b.record(t, spend(bank, fmt.Sprintf("2026-01-%02d", i%3+1), food, "1"))
	}
	seen, pages := map[string]bool{}, 0
	var after *ledger.Cursor
	for {
		found, next, err := b.Search(t.Context(), b.scope, ledger.Query{Min: "1"}, after)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range found {
			seen[one.ID] = true
		}
		pages++
		if after = next; after == nil {
			break
		}
	}
	if len(seen) != 205 || pages != 3 {
		t.Errorf("%d on %d pages", len(seen), pages)
	}
}
