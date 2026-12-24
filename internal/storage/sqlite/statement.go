package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// activeLine selects rows r that are statement lines.
const activeLine = "r.transaction_id IS NOT NULL AND r.released = 0"

// amountColumns returns NULL for an amount without a currency.
func amountColumns(a money.Amount) (minor, currency, scale any) {
	if a.Currency() == "" {
		return nil, nil, nil
	}
	return a.Minor(), a.Currency(), a.Scale()
}

func (s *Store) CreateImport(ctx context.Context, scope space.Scope, op ledger.Operation, im ledger.Import, rows []ledger.StatementRow, file []byte) (string, error) {
	mapping := ""
	if im.Mapping != nil {
		content, err := json.Marshal(im.Mapping)
		if err != nil {
			return "", err
		}
		mapping = string(content)
	}
	statements, err := json.Marshal(im.Statements)
	if err != nil {
		return "", err
	}
	return s.once(ctx, scope, op, "import.prepared", im.ID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO statement_import (id, space_id, account_id, format, source, mapping, fingerprint, part,
			unique_references, account_ending, statements, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			im.ID, scope.SpaceID(), im.AccountID, im.Format, im.Source, mapping, im.Fingerprint[:], im.Part, im.UniqueReferences,
			im.AccountEnding, string(statements), im.CreatedBy, stamp(im.CreatedAt)); err != nil {
			return err
		}
		if err := keepOriginal(ctx, tx, scope, im, file); err != nil {
			return err
		}
		insert, err := tx.PrepareContext(ctx, `INSERT INTO statement_row (import_id, number, space_id, account_id, statement, position, detail,
			booked, value, minor, currency, scale, original_minor, original_currency, original_scale, text, counterparty,
			bank_reference, payment_reference, reversal, problems, notes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = insert.Close() }()
		for _, r := range rows {
			problems, err := json.Marshal(r.Problems)
			if err != nil {
				return err
			}
			notes, err := json.Marshal(r.Notes)
			if err != nil {
				return err
			}
			minor, currency, scale := amountColumns(r.Amount)
			originalMinor, originalCurrency, originalScale := amountColumns(r.Original)
			if _, err := insert.ExecContext(ctx, im.ID, r.Number, scope.SpaceID(), im.AccountID, r.Statement, r.Position, r.Detail,
				r.Booked, r.Value, minor, currency, scale, originalMinor, originalCurrency, originalScale, r.Text, r.Counterparty,
				r.BankReference, r.PaymentReference, r.Reversal, string(problems), string(notes)); err != nil {
				return err
			}
		}
		return nil
	})
}

const selectImport = `SELECT i.id, i.account_id, i.format, i.source, i.mapping, i.fingerprint, i.part, i.unique_references, i.account_ending,
	i.statements, i.state, i.version, c.login_name, i.created_at, coalesce(b.login_name, ''), coalesce(i.booked_at, ''),
	coalesce(u.login_name, ''), coalesce(i.undone_at, ''),
	(SELECT count(*) FROM statement_row WHERE import_id = i.id),
	(SELECT count(*) FROM statement_row r WHERE r.import_id = i.id AND ` + activeLine + `),
	coalesce(o.size, 0), CASE WHEN o.size IS NULL THEN 0 ELSE s.keep_months END,
	CASE WHEN o.size IS NULL OR s.keep_months = 0 THEN '' ELSE coalesce(` + lastBooking + `, '') END
	FROM statement_import i JOIN space s ON s.id = i.space_id
	LEFT JOIN original o ON o.space_id = i.space_id AND o.fingerprint = i.fingerprint JOIN person c ON c.id = i.created_by LEFT JOIN person b ON b.id = i.booked_by
	LEFT JOIN person u ON u.id = i.undone_by WHERE i.space_id = ?`

func scanImport(scan func(...any) error) (im ledger.Import, err error) {
	var mapping, statements, created, booked, undone, lastBooked string
	var fingerprint []byte
	var months int
	if err := scan(&im.ID, &im.AccountID, &im.Format, &im.Source, &mapping, &fingerprint, &im.Part, &im.UniqueReferences, &im.AccountEnding,
		&statements, &im.State, &im.Version, &im.CreatedBy, &created, &im.BookedBy, &booked, &im.UndoneBy, &undone,
		&im.RowCount, &im.LineCount, &im.OriginalSize, &months, &lastBooked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ledger.ErrImport
		}
		return im, err
	}
	copy(im.Fingerprint[:], fingerprint)
	if mapping != "" {
		if err := json.Unmarshal([]byte(mapping), &im.Mapping); err != nil {
			return im, err
		}
	}
	if err := json.Unmarshal([]byte(statements), &im.Statements); err != nil {
		return im, err
	}
	for _, t := range []struct {
		text string
		to   *time.Time
	}{{created, &im.CreatedAt}, {booked, &im.BookedAt}, {undone, &im.UndoneAt}} {
		if t.text == "" {
			continue
		}
		if *t.to, err = time.Parse(timeFormat, t.text); err != nil {
			return im, err
		}
	}
	im.OriginalUntil, _, err = keptUntil(lastBooked, months)
	return im, err
}

func (s *Store) Imports(ctx context.Context, scope space.Scope) ([]ledger.Import, error) {
	rows, err := s.db.QueryContext(ctx, selectImport+" ORDER BY i.created_at DESC, i.id DESC", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Import
	for rows.Next() {
		im, err := scanImport(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	return out, rows.Err()
}

// ImportContent reads everything in one transaction, so that it fits together.
func (s *Store) ImportContent(ctx context.Context, scope space.Scope, id string) (ledger.ImportContent, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ledger.ImportContent{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return importContent(ctx, tx, scope, id)
}

func importContent(ctx context.Context, q querier, scope space.Scope, id string) (c ledger.ImportContent, err error) {
	if c.Import, err = scanImport(q.QueryRowContext(ctx, selectImport+" AND i.id = ?", scope.SpaceID(), id).Scan); err != nil {
		return c, err
	}
	if c.Rows, err = statementRows(ctx, q, scope, id); err != nil || c.State != ledger.ImportDraft {
		return c, err
	}
	err = q.QueryRowContext(ctx, `SELECT id FROM statement_import WHERE space_id = ? AND account_id = ? AND fingerprint = ? AND part = ?
		AND state = 'booked' ORDER BY booked_at DESC LIMIT 1`, scope.SpaceID(), c.AccountID, c.Fingerprint[:], c.Part).Scan(&c.BookedAs)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	// Only rows without a problem are compared.
	from, to := "9999-12-31", "0000-01-01"
	references, amounts := []string{}, map[int64]bool{}
	for _, r := range c.Rows {
		if len(r.Problems) > 0 {
			continue
		}
		from, to = min(from, r.Booked), max(to, r.Booked)
		amounts[r.Amount.Minor()] = true
		if c.UniqueReferences && r.BankReference != "" {
			references = append(references, r.BankReference)
		}
	}
	if len(amounts) == 0 {
		return c, nil
	}
	if c.Lines, err = statementLines(ctx, q, scope, c.AccountID, from, to, references); err != nil {
		return c, err
	}
	if c.Unconfirmed, err = unconfirmed(ctx, q, scope, c.AccountID, from, to, amounts); err != nil {
		return c, err
	}
	if c.Counterparts, err = counterparts(ctx, q, scope, c.AccountID, from, to, amounts); err != nil {
		return c, err
	}
	if c.Accounts, err = listAccounts(ctx, q, scope); err != nil {
		return c, err
	}
	if c.Rules, err = listRules(ctx, q, scope); err != nil {
		return c, err
	}
	var names []string
	for _, r := range c.Rows {
		names = append(names, r.Counterparty)
	}
	c.Frequencies, err = frequencies(ctx, q, scope, ledger.CounterpartyKeys(c.Rules, names))
	return c, err
}

// counterparts looks in the other open accounts for the opposite amounts.
func counterparts(ctx context.Context, q querier, scope space.Scope, accountID, from, to string, amounts map[int64]bool) ([]ledger.Counterpart, error) {
	opposite := make([]int64, 0, len(amounts))
	for a := range amounts {
		opposite = append(opposite, -a)
	}
	slices.Sort(opposite)
	content, err := json.Marshal(opposite)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `WITH other AS (
			SELECT a.id, a.currency FROM account a WHERE a.space_id = ?1 AND a.id <> ?2 AND a.kind IN ('bank', 'cash', 'card') AND a.closed = 0
				AND a.currency = (SELECT currency FROM account WHERE id = ?2)),
		amount AS (SELECT value AS minor FROM json_each(?7))
		SELECT a.id, e.transaction_id, e.id, e.date AS day, p.minor, p.currency, p.scale,
			coalesce((SELECT r.payment_reference FROM statement_row r WHERE r.account_id = a.id AND r.transaction_id = e.transaction_id
				AND `+activeLine+`), '')
		FROM other a CROSS JOIN posting p CROSS JOIN entry e ON e.id = p.entry_id
		WHERE p.space_id = ?1 AND p.account_id = a.id AND p.date BETWEEN date(?3, ?5) AND date(?4, ?6)
			AND p.minor IN (SELECT minor FROM amount) AND e.kind IN ('expense', 'income') AND e.original_currency IS NULL AND `+currentEntry+`
			AND NOT EXISTS (SELECT 1 FROM entry f WHERE f.refunds_id = e.transaction_id AND f.reverses_id IS NULL
				AND NOT EXISTS (SELECT 1 FROM entry r WHERE r.reverses_id = f.id))
		UNION ALL
		SELECT a.id, '', '', s.booked, s.minor, s.currency, s.scale, s.payment_reference
		FROM statement_import i CROSS JOIN other a ON a.id = i.account_id CROSS JOIN statement_row s ON s.import_id = i.id
		WHERE i.space_id = ?1 AND i.state = 'draft' AND s.problems IN ('[]', 'null') AND s.currency = a.currency
			AND s.booked BETWEEN date(?3, ?5) AND date(?4, ?6) AND s.minor IN (SELECT minor FROM amount)
			AND NOT EXISTS (SELECT 1 FROM statement_row r WHERE r.account_id = a.id AND r.booked = s.booked AND r.minor = s.minor AND `+activeLine+`)
		ORDER BY 2 DESC, day, 1`, scope.SpaceID(), accountID, from, to, fmt.Sprintf("-%d days", ledger.NearDays),
		fmt.Sprintf("+%d days", ledger.NearDays), string(content))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Counterpart
	for rows.Next() {
		var c ledger.Counterpart
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&c.AccountID, &c.TransactionID, &c.EntryID, &c.Date, &minor, &currency, &scale, &c.Reference); err != nil {
			return nil, err
		}
		if c.Change, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Flow counts a transaction on the day of its line, if it has one, because two
// banks can book a transfer on different days. An opening balance is there from
// the beginning of its day.
func (s *Store) Flow(ctx context.Context, scope space.Scope, accountID string, from, to ledger.Date) (f ledger.Flow, err error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return f, err
	}
	defer func() { _ = tx.Rollback() }()
	var before, until int64
	var currency string
	var scale int
	const flow = `WITH flow AS (
		SELECT e.transaction_id AS id, e.kind, r.number IS NOT NULL AS confirmed, coalesce(r.booked, e.date) AS day, p.minor
		FROM posting p CROSS JOIN entry e ON e.id = p.entry_id
		LEFT JOIN statement_row r ON r.account_id = ?2 AND r.transaction_id = e.transaction_id AND ` + activeLine + `
		WHERE p.space_id = ?1 AND p.account_id = ?2 AND ` + currentEntry + `) `
	err = tx.QueryRowContext(ctx, flow+`SELECT a.currency,
			coalesce((SELECT scale FROM posting WHERE space_id = ?1 AND account_id = ?2 LIMIT 1), 0),
			coalesce((SELECT sum(minor) FROM flow WHERE day < ?3 OR kind = 'opening' AND day = ?3), 0),
			coalesce((SELECT sum(minor) FROM flow WHERE day <= ?4), 0),
			EXISTS (SELECT 1 FROM flow WHERE day < ?3 OR kind = 'opening' AND day = ?3)
		FROM account a WHERE a.space_id = ?1 AND a.id = ?2`, scope.SpaceID(), accountID, from, to).Scan(&currency, &scale, &before, &until, &f.Started)
	if err != nil {
		return f, err
	}
	zero, err := money.New(0, currency)
	if err != nil {
		return f, err
	}
	f.Before, f.Until = zero, zero
	if before != 0 || until != 0 {
		var err1, err2 error
		f.Before, err1 = money.Restore(before, currency, scale)
		f.Until, err2 = money.Restore(until, currency, scale)
		if err := errors.Join(err1, err2); err != nil {
			return f, err
		}
	}
	later, err := scanFlow(tx.QueryContext(ctx, flow+`SELECT id, day, minor, ?4, ?5 FROM flow WHERE kind = 'opening' AND day > ?3`,
		scope.SpaceID(), accountID, from, currency, scale))
	if err != nil {
		return f, err
	}
	if len(later) > 0 {
		f.LaterOpening = &later[0]
		var sum int64
		if err := tx.QueryRowContext(ctx, flow+"SELECT coalesce(sum(minor), 0) FROM flow WHERE kind <> 'opening' AND day <= ?3",
			scope.SpaceID(), accountID, later[0].Date).Scan(&sum); err != nil {
			return f, err
		}
		if f.UntilOpening, err = money.Restore(sum, currency, scale); err != nil {
			return f, err
		}
	}
	f.Unconfirmed, err = scanFlow(tx.QueryContext(ctx, flow+`SELECT id, day, minor, ?5, ?6 FROM flow
		WHERE confirmed = 0 AND kind <> 'opening' AND day BETWEEN ?3 AND ?4 ORDER BY day, id`, scope.SpaceID(), accountID, from, to, currency, scale))
	if err != nil {
		return f, err
	}
	// Lines whose transaction was deleted or corrected since. Reversals cancel
	// out, so the sum over all versions is that of the current one.
	f.Changed, err = scanFlow(tx.QueryContext(ctx, `SELECT id, booked, now - minor, currency, scale FROM (
			SELECT r.transaction_id AS id, r.booked, r.minor, r.currency, r.scale, coalesce((SELECT sum(p.minor)
				FROM entry e CROSS JOIN posting p ON p.entry_id = e.id
				WHERE e.transaction_id = r.transaction_id AND p.account_id = r.account_id), 0) AS now
			FROM statement_row r WHERE r.account_id = ?2 AND r.space_id = ?1 AND `+activeLine+` AND r.booked BETWEEN ?3 AND ?4)
		WHERE now <> minor ORDER BY booked, id`, scope.SpaceID(), accountID, from, to))
	return f, err
}

func scanFlow(rows *sql.Rows, err error) ([]ledger.Unconfirmed, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Unconfirmed
	for rows.Next() {
		var u ledger.Unconfirmed
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&u.TransactionID, &u.Date, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if u.Change, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func statementRows(ctx context.Context, q querier, scope space.Scope, id string) ([]ledger.StatementRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT number, statement, position, detail, booked, value, coalesce(minor, 0), coalesce(currency, ''),
		coalesce(scale, 0), coalesce(original_minor, 0), coalesce(original_currency, ''), coalesce(original_scale, 0), text, counterparty,
		bank_reference, payment_reference, reversal, problems, notes, action, action_for, coalesce(category_id, ''), coalesce(connect_id, ''),
		coalesce(transfer_id, ''), category_chosen = 1 OR category_id IS NOT NULL, state, coalesce(transaction_id, ''), created, released
		FROM statement_row WHERE import_id = ? AND space_id = ? ORDER BY number`, id, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.StatementRow
	for rows.Next() {
		var r ledger.StatementRow
		var minor, originalMinor int64
		var currency, originalCurrency, problems, notes string
		var scale, originalScale int
		if err := rows.Scan(&r.Number, &r.Statement, &r.Position, &r.Detail, &r.Booked, &r.Value, &minor, &currency, &scale,
			&originalMinor, &originalCurrency, &originalScale, &r.Text, &r.Counterparty, &r.BankReference, &r.PaymentReference,
			&r.Reversal, &problems, &notes, &r.Choice.Action, &r.Choice.For, &r.Choice.CategoryID, &r.Choice.TransactionID, &r.Choice.TransferAccountID, &r.Choice.CategoryChosen,
			&r.State, &r.TransactionID, &r.Created, &r.Released); err != nil {
			return nil, err
		}
		r.Choice.Number = r.Number
		if currency != "" {
			if r.Amount, err = money.Restore(minor, currency, scale); err != nil {
				return nil, err
			}
		}
		if originalCurrency != "" {
			if r.Original, err = money.Restore(originalMinor, originalCurrency, originalScale); err != nil {
				return nil, err
			}
		}
		if err := errors.Join(json.Unmarshal([]byte(problems), &r.Problems), json.Unmarshal([]byte(notes), &r.Notes)); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func statementLines(ctx context.Context, q querier, scope space.Scope, accountID, from, to string, references []string) ([]ledger.Line, error) {
	list, err := json.Marshal(references)
	if err != nil {
		return nil, err
	}
	const line = ` FROM statement_row r WHERE r.account_id = ?1 AND ` + activeLine
	rows, err := q.QueryContext(ctx, `WITH found AS (
			SELECT r.import_id, r.number`+line+` AND r.booked BETWEEN ?3 AND ?4
			UNION SELECT r.import_id, r.number`+line+` AND r.bank_reference IN (SELECT value FROM json_each(?5)))
		SELECT r.transaction_id, r.booked, r.minor, r.currency, r.scale, r.text, r.counterparty, r.payment_reference,
			CASE WHEN i.unique_references = 1 THEN r.bank_reference ELSE '' END, i.source
		FROM found f CROSS JOIN statement_row r ON r.import_id = f.import_id AND r.number = f.number
		JOIN statement_import i ON i.id = r.import_id WHERE +r.space_id = ?2 ORDER BY i.booked_at, r.import_id, r.number`,
		accountID, scope.SpaceID(), from, to, string(list))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Line
	for rows.Next() {
		var l ledger.Line
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&l.TransactionID, &l.Booked, &minor, &currency, &scale, &l.Texts[0], &l.Texts[1], &l.Texts[2],
			&l.Reference, &l.Source); err != nil {
			return nil, err
		}
		if l.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// unconfirmed leaves out opening balances, which are no payments, and entries
// without a form, in which an account can occur more than once.
func unconfirmed(ctx context.Context, q querier, scope space.Scope, accountID, from, to string, amounts map[int64]bool) ([]ledger.Unconfirmed, error) {
	list := make([]int64, 0, len(amounts))
	for a := range amounts {
		list = append(list, a)
	}
	slices.Sort(list)
	content, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT e.transaction_id, e.date, p.minor, p.currency, p.scale
		FROM posting p CROSS JOIN entry e ON e.id = p.entry_id
		WHERE p.space_id = ?1 AND p.account_id = ?2 AND p.date BETWEEN date(?3, ?5) AND date(?4, ?6)
			AND p.minor IN (SELECT value FROM json_each(?7)) AND e.kind NOT IN ('opening', 'journal') AND `+currentEntry+`
			AND NOT EXISTS (SELECT 1 FROM statement_row r WHERE r.account_id = ?2 AND r.transaction_id = e.transaction_id AND `+activeLine+`)
		ORDER BY e.date, e.transaction_id`, scope.SpaceID(), accountID, from, to, fmt.Sprintf("-%d days", ledger.NearDays), fmt.Sprintf("+%d days", ledger.NearDays), string(content))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Unconfirmed
	for rows.Next() {
		var u ledger.Unconfirmed
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&u.TransactionID, &u.Date, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if u.Change, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// changeDraft locks a draft of this version and counts the change.
func changeDraft(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	var state ledger.ImportState
	res, err := tx.ExecContext(ctx, `UPDATE statement_import SET version = version + 1 WHERE space_id = ? AND id = ? AND version = ? AND state = 'draft'`,
		scope.SpaceID(), id, version)
	if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
		return err
	}
	err = tx.QueryRowContext(ctx, "SELECT state FROM statement_import WHERE space_id = ? AND id = ?", scope.SpaceID(), id).Scan(&state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ledger.ErrImport
	case err != nil:
		return err
	case state != ledger.ImportDraft:
		return ledger.ErrImportState
	}
	return ledger.ErrConflict
}

func (s *Store) SaveChoices(ctx context.Context, scope space.Scope, id string, version int64, choices []ledger.Choice) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "import.reviewed", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := changeDraft(ctx, tx, scope, id, version); err != nil {
			return err
		}
		for _, c := range choices {
			res, err := tx.ExecContext(ctx, `UPDATE statement_row SET action = ?, action_for = ?, category_id = nullif(?, ''), connect_id = nullif(?, ''),
				transfer_id = nullif(?, ''), category_chosen = ?
				WHERE import_id = ? AND space_id = ? AND number = ?`, c.Action, c.For, c.CategoryID, c.TransactionID, c.TransferAccountID, c.CategoryChosen, id, scope.SpaceID(), c.Number)
			if err := expectOne(res, err, ledger.ErrChoice); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteImport(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "import.discarded", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := changeDraft(ctx, tx, scope, id, version); err != nil {
			return err
		}
		for _, statement := range []string{"DELETE FROM statement_row WHERE space_id = ? AND import_id = ?",
			"DELETE FROM statement_import WHERE space_id = ? AND id = ?"} {
			if _, err := tx.ExecContext(ctx, statement, scope.SpaceID(), id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) BookImport(ctx context.Context, scope space.Scope, op ledger.Operation, id string,
	plan func(ledger.ImportContent, []ledger.Account) (ledger.Booking, error)) error {
	_, err := s.once(ctx, scope, op, "import.booked", id, func(tx *sql.Tx) error {
		c, err := importContent(ctx, tx, scope, id)
		if err != nil {
			return err
		}
		accounts, err := listAccounts(ctx, tx, scope)
		if err != nil {
			return err
		}
		booking, err := plan(c, accounts)
		if err != nil {
			return err
		}
		if len(booking.Rows) != len(c.Rows) {
			return errors.New("a booking must cover every row")
		}
		for _, a := range booking.Categories {
			if err := insertAccount(ctx, tx, scope.SpaceID(), a); err != nil {
				return err
			}
		}
		p := prepare(tx)
		defer p.close()
		for i, r := range booking.Rows {
			if r.Entry != nil {
				if err := insertEntry(ctx, p, scope, *r.Entry); err != nil {
					return err
				}
			}
			merged := ""
			if r.Merge != nil {
				old, err := currentVersion(ctx, p, scope, r.TransactionID)
				if err != nil {
					return err
				}
				reversal, transfer := r.Merge(old)
				for _, e := range []ledger.Entry{reversal, transfer} {
					if err := insertEntry(ctx, p, scope, e); err != nil {
						return err
					}
				}
				merged = transfer.ID
			}
			res, err := p.ExecContext(ctx, `UPDATE statement_row SET state = ?, transaction_id = nullif(?, ''), created = ?, merged_id = nullif(?, '')
				WHERE import_id = ? AND space_id = ? AND number = ?`, r.State, r.TransactionID, r.Entry != nil, merged, id, scope.SpaceID(), c.Rows[i].Number)
			if err := expectOne(res, err, ledger.ErrImport); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE statement_import SET state = 'booked', booked_by = ?, booked_at = ? WHERE space_id = ? AND id = ?",
			scope.PersonID(), now(), scope.SpaceID(), id)
		return err
	})
	return err
}

func currentVersion(ctx context.Context, q querier, scope space.Scope, transactionID string) (ledger.Entry, error) {
	ids, err := collectIDs(q.QueryContext(ctx, "SELECT e.id FROM entry e WHERE e.transaction_id = ? AND "+currentEntry, transactionID))
	if err != nil {
		return ledger.Entry{}, err
	}
	entries, err := loadEntries(ctx, q, scope, ids)
	if err == nil && len(entries) != 1 {
		err = ledger.ErrConflict
	}
	if err != nil {
		return ledger.Entry{}, err
	}
	return entries[0], nil
}

// byImport has the versions that imports made, or took back by undoing. They are
// no changes by a person.
const byImport = "SELECT merged_id FROM statement_row WHERE restored_id IS NOT NULL UNION ALL SELECT restored_id FROM statement_row WHERE restored_id IS NOT NULL"

func (s *Store) UndoImport(ctx context.Context, scope space.Scope, op ledger.Operation, id string, reverse, restore func(ledger.Entry) ledger.Entry) error {
	_, err := s.once(ctx, scope, op, "import.undone", id, func(tx *sql.Tx) error {
		var state ledger.ImportState
		if err := tx.QueryRowContext(ctx, "SELECT state FROM statement_import WHERE space_id = ? AND id = ?", scope.SpaceID(), id).Scan(&state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				err = ledger.ErrImport
			}
			return err
		}
		if state != ledger.ImportBooked {
			return ledger.ErrImportState
		}
		const created = " FROM statement_row s WHERE s.import_id = ?1 AND s.space_id = ?2 AND s.created = 1 AND "
		const corrected = "SELECT 1 FROM entry e WHERE e.transaction_id = s.transaction_id AND +e.reverses_id IS NULL AND e.id "
		changed, err := collectIDs(tx.QueryContext(ctx, "SELECT s.transaction_id"+created+`(
			EXISTS (`+corrected+`<> s.transaction_id AND NOT EXISTS (SELECT 1 FROM (`+byImport+`) b WHERE b.merged_id = e.id))
			OR EXISTS (SELECT 1 FROM entry e WHERE e.refunds_id = s.transaction_id AND `+currentEntry+`)
			OR EXISTS (SELECT 1 FROM statement_row r WHERE r.transaction_id = s.transaction_id AND r.import_id <> s.import_id AND `+activeLine+`))
			UNION ALL SELECT s.transaction_id FROM statement_row s WHERE s.import_id = ?1 AND s.space_id = ?2 AND s.merged_id IS NOT NULL
				AND EXISTS (`+corrected+`> s.merged_id)`, id, scope.SpaceID()))
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			return ledger.UndoError{TransactionIDs: changed}
		}
		// Deleted transactions need no reversal.
		current, err := collectIDs(tx.QueryContext(ctx, `SELECT e.id FROM statement_row s CROSS JOIN entry e ON e.transaction_id = s.transaction_id
			WHERE s.import_id = ? AND s.space_id = ? AND (s.created = 1 OR s.merged_id = e.id) AND `+currentEntry+` ORDER BY s.number`, id, scope.SpaceID()))
		if err != nil {
			return err
		}
		entries, err := loadEntries(ctx, tx, scope, current)
		if err != nil {
			return err
		}
		p := prepare(tx)
		defer p.close()
		for _, e := range entries {
			if err := insertEntry(ctx, p, scope, reverse(e)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE statement_row SET released = 1 WHERE import_id = ? AND space_id = ? AND transaction_id IS NOT NULL",
			id, scope.SpaceID()); err != nil {
			return err
		}
		for _, e := range entries {
			if e.Kind != ledger.Transfer {
				continue
			}
			// Nothing comes back if the import created the transfer.
			before, err := collectIDs(tx.QueryContext(ctx, `SELECT e.id FROM statement_row s CROSS JOIN entry e ON e.transaction_id = s.transaction_id
				WHERE s.import_id = ? AND s.merged_id = ? AND e.id < s.merged_id AND +e.reverses_id IS NULL ORDER BY e.id DESC LIMIT 1`, id, e.ID))
			if err != nil {
				return err
			}
			old, err := loadEntries(ctx, tx, scope, before)
			if err != nil {
				return err
			}
			for _, o := range old {
				o = restore(o)
				if err := insertEntry(ctx, p, scope, o); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE statement_row SET restored_id = ? WHERE import_id = ? AND merged_id = ?", o.ID, id, e.ID); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE statement_import SET state = 'undone', undone_by = ?, undone_at = ? WHERE space_id = ? AND id = ?",
			scope.PersonID(), now(), scope.SpaceID(), id)
		return err
	})
	return err
}

func (s *Store) LastEntries(ctx context.Context, scope space.Scope, transactionIDs []string) ([]ledger.Entry, error) {
	list, err := json.Marshal(append([]string{}, transactionIDs...))
	if err != nil {
		return nil, err
	}
	return s.entriesWhere(ctx, scope, `SELECT last FROM (SELECT (SELECT e.id FROM entry e WHERE e.transaction_id = j.value
			AND +e.space_id = ? AND +e.reverses_id IS NULL ORDER BY e.created_at DESC, e.id DESC LIMIT 1) AS last FROM json_each(?) j)
		WHERE last IS NOT NULL`, scope.SpaceID(), string(list))
}
