// Package importer turns statement files into rows with exact amounts. It
// reports what it cannot read instead of guessing, and knows neither the
// database nor spaces (ADR-0011). Texts of a file are untrusted data.
package importer

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/pblumer/moolah/internal/money"
)

// Limits of one file.
const (
	MaxBytes = 20 << 20
	MaxRows  = 20_000

	maxColumns = 200
	maxField   = 10_000 // bytes
	maxText    = 500    // characters that are kept of a text
)

// Errors that concern the whole file. They never quote it.
var (
	ErrTooLarge  = fmt.Errorf("the file is larger than %d MB", MaxBytes>>20)
	ErrRows      = fmt.Errorf("the file has more than %d rows", MaxRows)
	ErrFormat    = errors.New("the file format is not supported")
	ErrDamaged   = errors.New("the file is damaged")
	ErrEmpty     = errors.New("the file contains no statement")
	ErrProfile   = errors.New("the column mapping is incomplete or contradictory")
	ErrColumns   = errors.New("the columns of the mapping are not in the file, or more than once")
	ErrDates     = errors.New("the date format is not clear from the file")
	ErrDecimals  = errors.New("the decimal separator is not clear from the file")
	ErrDirection = errors.New("the debit column has amounts with and without a minus sign")
)

// VersionError names a message of ISO 20022 that is not supported.
type VersionError struct{ Name string }

func (e VersionError) Error() string { return "this version is not supported: " + e.Name }

// Code names a problem of a row or a remark on it. The interface translates it.
type Code string

// Problems. A row with one of them cannot be booked as it is.
const (
	NoDate         Code = "date_missing"
	BadDate        Code = "date_invalid"
	NoAmount       Code = "amount_missing"
	BadAmount      Code = "amount_invalid"
	ZeroAmount     Code = "amount_zero"
	BadDirection   Code = "direction_unclear"
	OtherCurrency  Code = "currency_differs"
	UnknownMoney   Code = "currency_unsupported"
	NotBooked      Code = "not_booked"       // announced or pending at the bank
	BadBalance     Code = "balance_invalid"  // of a statement
	BalanceDiffers Code = "balance_mismatch" // of a statement
)

// Remarks.
const (
	TextCut        Code = "text_cut"
	NoValueDate    Code = "value_date_invalid"
	NoOriginal     Code = "original_amount_invalid"
	DetailsDropped Code = "details_not_split" // a collective entry is one row
)

// Row is one movement as the bank wrote it.
type Row struct {
	// Position is the line of a text file or the number of the entry in an
	// XML statement. Detail counts the parts of a collective entry from 1.
	Position, Detail int
	Booked, Value    string       // YYYY-MM-DD, or empty
	Amount           money.Amount // negative if money leaves the account
	Original         money.Amount // before conversion; without a currency if absent
	Text             string
	Counterparty     string
	BankReference    string // given by the bank to identify the movement
	PaymentReference string // given by the payee, such as a QR reference
	Reversal         bool
	Problems, Notes  []Code
}

// Balance is an amount at the beginning or the end of a day.
type Balance struct {
	Date   string // may be empty
	Amount money.Amount
}

// Statement is the content of a file for one account.
type Statement struct {
	// AccountEnding has the last characters of the account number, so that a
	// person can recognize the account. The number itself is not kept.
	AccountEnding string
	// Account is equal for statements of the same account in this file. It
	// counts from 1 in the order of the file.
	Account          int
	Currency         string
	From, To         string
	Opening, Closing *Balance
	Rows             []Row
	// Ignored lists lines of a text file without date and amount, such as a
	// title or a remark at the end.
	Ignored  []int
	Problems []Code
	number   string // of the account, only while reading the file
}

// Kind is a file format that can be recognized from the content.
type Kind string

const (
	KindXML     Kind = "xml"
	KindPDF     Kind = "pdf"
	KindText    Kind = "text"
	KindUnknown Kind = ""
)

// Detect looks at the content and never at a file name.
func Detect(data []byte) Kind {
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), " \t\r\n")
	wide := bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff})
	switch {
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return KindPDF
	case len(trimmed) == 0 || !wide && bytes.IndexByte(data, 0) >= 0:
		return KindUnknown
	case trimmed[0] == '<':
		return KindXML
	}
	return KindText
}

func (r *Row) problem(c Code) { r.Problems = append(r.Problems, c) }
func (r *Row) note(c Code)    { r.Notes = append(r.Notes, c) }

// clean makes a text of one line without invisible characters.
func (r *Row) clean(parts ...string) string {
	var kept []string
	for _, p := range parts {
		p = strings.Join(strings.Fields(strings.Map(func(c rune) rune {
			switch {
			case unicode.IsSpace(c):
				return ' '
			case unicode.IsControl(c), unicode.Is(unicode.Cf, c):
				return -1
			}
			return c
		}, p)), " ")
		if p != "" {
			kept = append(kept, p)
		}
	}
	text := strings.Join(kept, ", ")
	if runes := []rune(text); len(runes) > maxText {
		r.note(TextCut)
		return strings.TrimSpace(string(runes[:maxText]))
	}
	return text
}

// day returns a valid date as YYYY-MM-DD, or nothing.
func day(text string) string {
	if d, err := time.Parse(time.DateOnly, text); err != nil || d.Year() < 1900 {
		return ""
	}
	return text
}

var decimalNumber = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// amount reads a decimal number exactly. Zeros beyond the decimals of the
// currency are dropped, other digits there are an error.
func amount(text, currency string) (money.Amount, error) {
	if !decimalNumber.MatchString(text) {
		return money.Amount{}, money.ErrFormat
	}
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return money.Parse(text, currency)
}

func ending(account string) string {
	account = strings.Map(func(c rune) rune {
		if c < 128 && (unicode.IsDigit(c) || unicode.IsLetter(c)) {
			return c
		}
		return -1
	}, account)
	// Of a short number, the ending would be most of it.
	if len(account) < 8 {
		return ""
	}
	return account[len(account)-4:]
}

// chain adds the amounts to a balance. It stops at rows without an amount.
func chain(start money.Amount, rows []Row) (money.Amount, bool) {
	for _, r := range rows {
		if r.Amount.Currency() == "" {
			return start, false
		}
		sum, err := start.Add(r.Amount)
		if err != nil {
			return start, false
		}
		start = sum
	}
	return start, true
}
