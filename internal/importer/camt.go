package importer

import (
	"context"
	"encoding/xml"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/pblumer/moolah/internal/charset"
	"github.com/pblumer/moolah/internal/money"
)

const (
	isoPrefix = "urn:iso:std:iso:20022:tech:xsd:"
	maxDepth  = 40
	maxNodes  = 500_000 // in one entry
)

// camtVersions are the supported messages. Add one only with a fixture.
var camtVersions = []string{"camt.053.001.02", "camt.053.001.04", "camt.053.001.08"}

var isoMessage = regexp.MustCompile(`^[a-z]{4}\.\d{3}\.\d{3}\.\d{2}$`)

// node is an element of the namespace of the document.
type node struct {
	name, currency string
	text           strings.Builder
	children       []*node
}

// at follows a path of first children. A missing element is an empty node.
func (n *node) at(path ...string) *node {
	for _, name := range path {
		i := slices.IndexFunc(n.children, func(c *node) bool { return c.name == name })
		if i < 0 {
			return &node{}
		}
		n = n.children[i]
	}
	return n
}

func (n *node) all(name string) (found []*node) {
	for _, c := range n.children {
		if c.name == name {
			found = append(found, c)
		}
	}
	return found
}

func (n *node) value() string { return strings.TrimSpace(n.text.String()) }

// first returns the first value that is not empty.
func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// ParseCAMT reads a bank statement of ISO 20022 (camt.053).
func ParseCAMT(ctx context.Context, data []byte) ([]Statement, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	text, _ := charset.Decode(data)
	d := xml.NewDecoder(strings.NewReader(text))
	// The text is decoded already, whatever the declaration says.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var (
		statements []Statement
		space      string
		path       []string // open elements above the node that is read
		rows       int
		ended      bool
	)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ErrDamaged
		}
		switch t := token.(type) {
		case xml.Directive: // a document type has no place in a statement
			return nil, ErrDamaged
		case xml.StartElement:
			if ended {
				return nil, ErrDamaged
			}
			if len(path) == 0 {
				if space, err = version(t.Name); err != nil {
					return nil, err
				}
			}
			switch {
			case t.Name.Space != space:
				if err := d.Skip(); err != nil {
					return nil, ErrDamaged
				}
			case len(path) == 0, len(path) == 1 && t.Name.Local == "BkToCstmrStmt":
				path = append(path, t.Name.Local)
			case len(path) == 2 && t.Name.Local == "Stmt":
				path = append(path, t.Name.Local)
				statements = append(statements, Statement{})
			case len(path) == 3:
				n, err := read(d, t, space)
				if err != nil {
					return nil, err
				}
				s := &statements[len(statements)-1]
				before := len(s.Rows)
				s.add(n)
				if rows += len(s.Rows) - before; rows > MaxRows {
					return nil, ErrRows
				}
			default:
				if err := d.Skip(); err != nil {
					return nil, ErrDamaged
				}
			}
		case xml.EndElement:
			if path = path[:len(path)-1]; len(path) == 0 {
				ended = true
			}
		}
	}
	if len(statements) == 0 {
		return nil, ErrEmpty
	}
	for i := range statements {
		statements[i].finish()
	}
	tellApart(statements)
	return statements, nil
}

// tellApart numbers the accounts of a file. One number can stand for accounts
// in several currencies. Statements without a number are not taken together.
func tellApart(statements []Statement) {
	known, last := map[[2]string]int{}, 0
	for i := range statements {
		s := &statements[i]
		key := [2]string{s.number, s.Currency}
		if s.Account = known[key]; s.Account == 0 || s.number == "" {
			last++
			s.Account, known[key] = last, last
		}
		s.number = ""
	}
}

func version(root xml.Name) (string, error) {
	name, iso := strings.CutPrefix(root.Space, isoPrefix)
	switch {
	case root.Local != "Document" || !iso || !isoMessage.MatchString(name):
		return "", ErrFormat
	case !slices.Contains(camtVersions, name):
		return "", VersionError{name}
	}
	return root.Space, nil
}

// read returns an element with everything below it that has the namespace.
func read(d *xml.Decoder, start xml.StartElement, space string) (*node, error) {
	create := func(e xml.StartElement) *node {
		n := &node{name: e.Name.Local}
		for _, a := range e.Attr {
			if a.Name.Space == "" && a.Name.Local == "Ccy" {
				n.currency = a.Value
			}
		}
		return n
	}
	root := create(start)
	stack, count := []*node{root}, 1
	for len(stack) > 0 {
		token, err := d.Token()
		if err != nil {
			return nil, ErrDamaged
		}
		top := stack[len(stack)-1]
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Space != space {
				if err := d.Skip(); err != nil {
					return nil, ErrDamaged
				}
				continue
			}
			if count++; count > maxNodes || len(stack) == maxDepth {
				return nil, ErrDamaged
			}
			n := create(t)
			top.children = append(top.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if top.text.Len()+len(t) > maxField {
				return nil, ErrDamaged
			}
			top.text.Write(t)
		}
	}
	return root, nil
}

func (s *Statement) problem(c Code) {
	if !slices.Contains(s.Problems, c) {
		s.Problems = append(s.Problems, c)
	}
}

// add takes one child of a statement.
func (s *Statement) add(n *node) {
	switch n.name {
	case "FrToDt":
		s.From, s.To = date(n.at("FrDtTm")), date(n.at("ToDtTm"))
	case "Acct":
		s.number = first(n.at("Id", "IBAN").value(), n.at("Id", "Othr", "Id").value())
		s.AccountEnding = ending(s.number)
		s.Currency = n.at("Ccy").value()
	case "Bal":
		kind := n.at("Tp", "CdOrPrtry", "Cd").value()
		if kind != "OPBD" && kind != "PRCD" && kind != "CLBD" {
			return
		}
		a, _, code := signed(n.at("Amt"), n.at("CdtDbtInd"))
		if code != "" {
			s.problem(BadBalance)
			return
		}
		b := &Balance{date(n.at("Dt")), a}
		switch {
		case kind == "CLBD":
			s.Closing = b
		case kind == "OPBD" || s.Opening == nil:
			s.Opening = b
		}
	case "Ntry":
		position := 1
		if len(s.Rows) > 0 {
			position = s.Rows[len(s.Rows)-1].Position + 1
		}
		s.Rows = append(s.Rows, entry(n, position)...)
	}
}

// date reads a date as the bank wrote it. A time and its zone do not move it.
func date(n *node) string {
	text := first(n.at("Dt").value(), n.at("DtTm").value(), n.value())
	if len(text) > 10 && text[10] == 'T' {
		text = text[:10]
	}
	return day(text)
}

// signed reads an amount and its direction.
func signed(amt, indicator *node) (a money.Amount, currency string, problem Code) {
	if amt.value() == "" {
		return a, amt.currency, NoAmount
	}
	if !money.Supported(amt.currency) {
		return a, amt.currency, UnknownMoney
	}
	a, err := amount(amt.value(), amt.currency)
	if err != nil || a.Sign() < 0 { // the direction has its own element
		return money.Amount{}, amt.currency, BadAmount
	}
	switch indicator.value() {
	case "CRDT":
		return a, amt.currency, ""
	case "DBIT":
		return a.Neg(), amt.currency, ""
	}
	return money.Amount{}, amt.currency, BadDirection
}

// entry returns one row, or one for every part of a collective entry if the
// parts add up to it. It never returns both.
func entry(n *node, position int) []Row {
	total := Row{Position: position, Booked: date(n.at("BookgDt")), Value: date(n.at("ValDt")),
		Reversal: n.at("RvslInd").value() == "true" || n.at("RvslInd").value() == "1"}
	if status := first(n.at("Sts", "Cd").value(), n.at("Sts").value()); status != "BOOK" {
		total.problem(NotBooked)
	} else if total.Booked == "" {
		if n.at("BookgDt").name == "" {
			total.problem(NoDate)
		} else {
			total.problem(BadDate)
		}
	}
	if total.Value == "" && n.at("ValDt").name != "" {
		total.note(NoValueDate)
	}
	var code Code
	if total.Amount, _, code = signed(n.at("Amt"), n.at("CdtDbtInd")); code != "" {
		total.problem(code)
	} else if total.Amount.Sign() == 0 {
		total.problem(ZeroAmount)
	}
	total.BankReference = total.clean(n.at("AcctSvcrRef").value())

	var details []*node
	for _, d := range n.all("NtryDtls") {
		details = append(details, d.all("TxDtls")...)
	}
	if len(details) > 1 {
		if rows := split(total, details, n); rows != nil {
			return rows
		}
		total.note(DetailsDropped)
		total.Text = total.clean(n.at("AddtlNtryInf").value())
		return []Row{total}
	}
	if len(details) == 1 {
		total.describe(details[0], n)
	} else {
		total.Text = total.clean(n.at("AddtlNtryInf").value())
		total.original(n.at("AmtDtls"))
	}
	return []Row{total}
}

func split(total Row, details []*node, n *node) []Row {
	if len(total.Problems) > 0 {
		return nil
	}
	rows := make([]Row, 0, len(details))
	for i, d := range details {
		amt, indicator := d.at("Amt"), d.at("CdtDbtInd")
		if amt.name == "" { // version 02 has the amount only here
			amt = d.at("AmtDtls", "TxAmt", "Amt")
		}
		if indicator.name == "" {
			indicator = n.at("CdtDbtInd")
		}
		r := total
		r.Notes = slices.Clone(total.Notes)
		r.Detail, r.BankReference = i+1, ""
		a, currency, code := signed(amt, indicator)
		if code != "" || a.Sign() == 0 || currency != total.Amount.Currency() {
			return nil
		}
		r.Amount = a
		r.describe(d, n)
		rows = append(rows, r)
	}
	zero, _ := total.Amount.Sub(total.Amount)
	if sum, ok := chain(zero, rows); !ok || sum != total.Amount {
		return nil
	}
	return rows
}

// describe takes texts, parties and references from the details.
func (r *Row) describe(d, n *node) {
	var texts []string
	for _, u := range d.at("RmtInf").all("Ustrd") {
		texts = append(texts, u.value())
	}
	if len(texts) == 0 {
		texts = append(texts, first(d.at("AddtlTxInf").value(), n.at("AddtlNtryInf").value()))
	}
	r.Text = r.clean(strings.Join(texts, " "))
	// The roles are those of the original payment, also in a reversal.
	role := "Dbtr"
	if (r.Amount.Sign() < 0) != r.Reversal {
		role = "Cdtr"
	}
	parties := d.at("RltdPties")
	r.Counterparty = r.clean(first(
		parties.at(role, "Pty", "Nm").value(), parties.at(role, "Nm").value(),
		parties.at("Ultmt"+role, "Pty", "Nm").value(), parties.at("Ultmt"+role, "Nm").value()))
	r.PaymentReference = r.clean(d.at("RmtInf", "Strd", "CdtrRefInf", "Ref").value())
	if ref := r.clean(d.at("Refs", "AcctSvcrRef").value()); ref != "" {
		r.BankReference = ref
	}
	r.original(d.at("AmtDtls"))
	if r.Original.Currency() == "" {
		r.original(n.at("AmtDtls"))
	}
}

// original keeps the amount in another currency.
func (r *Row) original(details *node) {
	for _, kind := range []string{"InstdAmt", "TxAmt"} {
		amt := details.at(kind, "Amt")
		if amt.name == "" || amt.currency == r.Amount.Currency() {
			continue
		}
		a, err := amount(amt.value(), amt.currency)
		if err != nil || a.Sign() <= 0 {
			if !slices.Contains(r.Notes, NoOriginal) {
				r.note(NoOriginal)
			}
			continue
		}
		if r.Amount.Sign() < 0 {
			a = a.Neg()
		}
		r.Original = a
		return
	}
}

// finish checks the currency and compares the balances with the rows.
func (s *Statement) finish() {
	if s.Currency == "" {
		switch {
		case s.Closing != nil:
			s.Currency = s.Closing.Amount.Currency()
		case s.Opening != nil:
			s.Currency = s.Opening.Amount.Currency()
		}
	}
	var booked []Row
	for i := range s.Rows {
		r := &s.Rows[i]
		if c := r.Amount.Currency(); c != "" && s.Currency != "" && c != s.Currency {
			r.problem(OtherCurrency)
		}
		if !slices.Contains(r.Problems, NotBooked) {
			booked = append(booked, *r)
		}
	}
	if s.Opening == nil || s.Closing == nil {
		return
	}
	if sum, ok := chain(s.Opening.Amount, booked); !ok || sum != s.Closing.Amount {
		s.problem(BalanceDiffers)
	}
}
