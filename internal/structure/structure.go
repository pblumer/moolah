// Package structure describes how a statement file is built without showing
// what is in it. People can pass the report on, so that a parser can be
// written without anybody else seeing the statement.
package structure

import (
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxBytes is the largest file that is described.
	MaxBytes = 20 << 20

	maxColumns  = 200
	maxDepth    = 64
	maxPaths    = 2000
	maxPatterns = 8 // per column or element
	firstRows   = 15
	lastRows    = 5
)

// The errors never quote the file.
var (
	ErrTooLarge = fmt.Errorf("the file is larger than %d MB", MaxBytes>>20)
	ErrPDF      = errors.New("PDF files are not supported yet")
	ErrFormat   = errors.New("the file is neither XML nor a text with columns")
	ErrComplex  = errors.New("the file has too many columns, levels or different elements")
)

const intro = `Structure report, version 1

Letters are replaced by x, digits by 9; 9… stands for five or more digits.
Readable words come from a fixed list of column titles, currencies and
ISO 20022 names and codes. Read the report before you pass it on.

`

// Describe returns the report on a file.
func Describe(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > MaxBytes {
		return "", ErrTooLarge
	}
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		return "", ErrPDF
	}
	text, encoding := decode(data)
	if strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) {
		return "", ErrFormat
	}
	var b strings.Builder
	b.WriteString(intro)
	fmt.Fprintf(&b, "Encoding: %s\n", encoding)
	if strings.HasPrefix(strings.TrimSpace(text), "<") {
		err = describeXML(&b, text)
	} else {
		err = describeCSV(&b, text)
	}
	if err != nil {
		return "", err
	}
	return b.String(), nil
}

// decode never fails: bytes that are not UTF-8 are read as Windows-1252.
func decode(data []byte) (text, encoding string) {
	switch {
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		return strings.ToValidUTF8(string(data[3:]), "?"), "UTF-8 with byte order mark"
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		return decode16(data[2:], 0, 1), "UTF-16, little endian"
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		return decode16(data[2:], 1, 0), "UTF-16, big endian"
	case !utf8.Valid(data):
		runes := make([]rune, len(data))
		for i, c := range data {
			switch {
			case c == 0x92: // the apostrophe in 1’000
				runes[i] = '’'
			case c >= 0x80 && c < 0xa0:
				runes[i] = '?'
			default:
				runes[i] = rune(c)
			}
		}
		return string(runes), "not UTF-8, read as Windows-1252"
	case slices.ContainsFunc(data, func(c byte) bool { return c >= 0x80 }):
		return string(data), "UTF-8"
	}
	return string(data), "ASCII only"
}

func decode16(data []byte, low, high int) string {
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = uint16(data[2*i+low]) | uint16(data[2*i+high])<<8
	}
	return string(utf16.Decode(units))
}

// counter counts patterns in the order of their first appearance.
type counter struct {
	names  []string
	counts map[string]int
	others int
}

func (c *counter) add(name string) {
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	if c.counts[name] == 0 {
		if len(c.names) == maxPatterns {
			c.others++
			return
		}
		c.names = append(c.names, name)
	}
	c.counts[name]++
}

func (c *counter) String() string {
	var parts []string
	for _, name := range c.names {
		shown := "[" + name + "]"
		if name == "" {
			shown = "empty"
		}
		parts = append(parts, fmt.Sprintf("%s %d times", shown, c.counts[name]))
	}
	if c.others > 0 {
		parts = append(parts, fmt.Sprintf("other patterns %d times", c.others))
	}
	return strings.Join(parts, ", ")
}

// values describes the content of a column or an element.
type values struct{ patterns, orders counter }

func (v *values) add(value, pattern string) {
	v.patterns.add(pattern)
	if o := order(value); o != "" {
		v.orders.add(o)
	}
}

func (v *values) String() string {
	s := v.patterns.String()
	if len(v.orders.names) > 0 {
		s += "; dates " + strings.Join(v.orders.names, " and ")
	}
	return s
}

func describeCSV(b *strings.Builder, text string) error {
	separator, rows := split(text)
	if rows == nil {
		return ErrFormat
	}
	names := map[rune]string{';': "semicolon", ',': "comma", '\t': "tab", '|': "vertical bar"}
	ends := "LF"
	if strings.Contains(text, "\r\n") {
		ends = "CRLF"
	} else if strings.Contains(text, "\r") {
		ends = "CR"
	}
	fmt.Fprintf(b, "Format: text with columns\nSeparator: %s\nLine ends: %s\nQuotation marks: %t\nRows without empty lines: %d\n",
		names[separator], ends, strings.Contains(text, `"`), len(rows))

	widths := map[int][]*values{}
	counts := map[int]int{}
	var order []int
	for _, row := range rows {
		n := len(row)
		if n > maxColumns {
			return ErrComplex
		}
		if widths[n] == nil {
			if len(order) == maxColumns {
				return ErrComplex
			}
			order = append(order, n)
			for range n {
				widths[n] = append(widths[n], &values{})
			}
		}
		counts[n]++
		for i, cell := range row {
			widths[n][i].add(cell, mask(cell))
		}
	}

	show := func(from, to int) {
		for i := from; i < to; i++ {
			fmt.Fprintf(b, "  %d:", i+1)
			for _, cell := range rows[i] {
				fmt.Fprintf(b, " [%s]", mask(cell))
			}
			b.WriteString("\n")
		}
	}
	first := min(firstRows, len(rows))
	b.WriteString("\nFirst rows:\n")
	show(0, first)
	if last := max(first, len(rows)-lastRows); last < len(rows) {
		b.WriteString("\nLast rows:\n")
		show(last, len(rows))
	}
	for _, n := range order {
		fmt.Fprintf(b, "\nRows with %d columns: %d\n", n, counts[n])
		for i, v := range widths[n] {
			fmt.Fprintf(b, "  column %d: %s\n", i+1, v)
		}
	}
	return nil
}

// split chooses the separator that gives most rows the same number of
// columns, and more columns if there is a tie.
func split(text string) (separator rune, rows [][]string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	best, width := 0, 0
	for _, s := range []rune{';', '\t', ',', '|'} {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma, r.LazyQuotes, r.FieldsPerRecord = s, true, -1
		all, err := r.ReadAll()
		if err != nil {
			continue
		}
		counts := map[int]int{}
		for _, row := range all {
			counts[len(row)]++
		}
		for n, count := range counts {
			if n > 1 && (count > best || count == best && n > width) {
				best, width, separator, rows = count, n, s, all
			}
		}
	}
	return separator, rows
}

var (
	isoSpace = regexp.MustCompile(`^urn:iso:std:iso:20022:tech:xsd:[a-z]{4}\.\d{3}\.\d{3}\.\d{2}$`)
	isoName  = regexp.MustCompile(`^[A-Z][A-Za-z]{0,34}$`)
	isoCode  = regexp.MustCompile(`^(Cd|SubFmlyCd|CdtDbtInd|Sts|Prtry|.*Ind)$`)
)

// element describes all elements with the same path.
type element struct {
	path       string
	count      int
	most       int // in one parent
	values     values
	attributes []string // in the order of appearance
	attribute  map[string]*values
}

// open is an element whose end was not read yet.
type open struct {
	*element
	name     string
	iso      bool
	text     strings.Builder
	children map[string]int
}

func describeXML(b *strings.Builder, text string) error {
	b.WriteString("Format: XML\n")
	d := xml.NewDecoder(strings.NewReader(text))
	// The text is decoded already, whatever the declaration says.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	elements := map[string]*element{}
	var order []*element
	stack := []*open{{children: map[string]int{}, element: &element{}}}
	spaces := &counter{}
	for {
		token, err := d.Token()
		if err == io.EOF && len(order) > 0 {
			break
		}
		if err != nil {
			line, _ := d.InputPos()
			return fmt.Errorf("the XML is damaged at line %d", line)
		}
		parent := stack[len(stack)-1]
		switch t := token.(type) {
		case xml.StartElement:
			if len(stack) > maxDepth {
				return ErrComplex
			}
			o := &open{iso: isoSpace.MatchString(t.Name.Space), name: "x", children: map[string]int{}}
			if o.iso && isoName.MatchString(t.Name.Local) {
				o.name = t.Name.Local
			}
			path := parent.path + "/" + o.name
			e := elements[path]
			if e == nil {
				if len(order) == maxPaths {
					return ErrComplex
				}
				e = &element{path: path, attribute: map[string]*values{}}
				elements[path] = e
				order = append(order, e)
			}
			o.element = e
			e.count++
			parent.children[path]++
			e.most = max(e.most, parent.children[path])
			for _, a := range t.Attr {
				if a.Name.Local == "xmlns" || a.Name.Space == "xmlns" {
					if isoSpace.MatchString(a.Value) {
						spaces.add(a.Value)
					} else {
						spaces.add("other")
					}
					continue
				}
				name := "x"
				if o.iso && a.Name.Space == "" && isoName.MatchString(a.Name.Local) {
					name = a.Name.Local
				}
				v := e.attribute[name]
				if v == nil {
					if len(e.attributes) == maxPatterns {
						return ErrComplex
					}
					v = &values{}
					e.attribute[name] = v
					e.attributes = append(e.attributes, name)
				}
				v.add(a.Value, mask(a.Value))
			}
			stack = append(stack, o)
		case xml.EndElement:
			value := strings.TrimSpace(parent.text.String())
			switch {
			case value == "" && len(parent.children) > 0:
			case parent.iso && isoCode.MatchString(parent.name) && codes[value]:
				parent.values.patterns.add(value)
			default:
				parent.values.add(value, mask(value))
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			parent.text.Write(t)
		}
	}
	fmt.Fprintf(b, "Namespaces: %s\n\nElements:\n", spaces)
	for _, e := range order {
		fmt.Fprintf(b, "  %s: %d, at most %d in one parent\n", e.path, e.count, e.most)
		if len(e.values.patterns.names) > 0 {
			fmt.Fprintf(b, "    content: %s\n", &e.values)
		}
		for _, name := range e.attributes {
			fmt.Fprintf(b, "    attribute %s: %s\n", name, e.attribute[name])
		}
	}
	return nil
}
