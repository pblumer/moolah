package structure

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"

	"github.com/pblumer/moolah/internal/pdftext"
)

// secrets are synthetic values that must not appear in any report.
var secrets = []string{"Muster", "Anna", "Müller", "Beispielweg", "CH9300762011623852957", "0076", "762011", "4711", "1234.55",
	"1'234", "987654", "17.03.2026", "2026-03-17", "Zahnarzt", "RF18", "geheim"}

func noSecrets(t *testing.T, report string) {
	t.Helper()
	report = strings.TrimPrefix(report, intro)
	for _, s := range secrets {
		if strings.Contains(strings.ToLower(report), strings.ToLower(s)) {
			t.Errorf("the report contains %q:\n%s", s, report)
		}
	}
}

func contains(t *testing.T, report string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(report, p) {
			t.Errorf("the report lacks %q:\n%s", p, report)
		}
	}
}

func describe(t *testing.T, file string) string {
	t.Helper()
	report, err := Describe(t.Context(), strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	noSecrets(t, report)
	return report
}

const table = "Konto:;CH9300762011623852957\r\nInhaber Muster;Anna Müller\r\n\r\n" +
	"Datum;Buchungstext;Betrag;Währung;Saldo Muster\r\n" +
	"17.03.2026;\"Zahnarzt Dr. Müller; Beispielweg 4711\";-1'234.55;CHF;987654.00\r\n" +
	"01.02.2026;Anna Muster RF18;20.00;CHF;1’234.55\r\n"

func TestColumns(t *testing.T) {
	report := describe(t, table)
	contains(t, report, "Encoding: UTF-8\n", "Separator: semicolon", "Line ends: CRLF", "Quotation marks: true",
		"1: [Konto:] [x9…]", "3: [Datum] [Buchungstext] [Betrag] [Währung] [x x]",
		"4: [99.99.9999] [x x. x; x 9999] [-9'999.99] [CHF] [9….99]", "[9’999.99]",
		"column 1: [Datum] 1 times, [99.99.9999] 2 times; dates day first")

	latin := strings.NewReplacer("ü", "\xfc", "ä", "\xe4", "’", "\x92").Replace(table)
	contains(t, describe(t, latin), "read as Windows-1252", "[Währung]", "[9’999.99]")
	contains(t, describe(t, "\xef\xbb\xbf"+table), "byte order mark", "1: [Konto:]")
	for _, big := range []bool{false, true} {
		file := []byte{0xff, 0xfe}
		if big {
			file = []byte{0xfe, 0xff}
		}
		for _, u := range utf16.Encode([]rune(table)) {
			if big {
				file = append(file, byte(u>>8), byte(u))
			} else {
				file = append(file, byte(u), byte(u>>8))
			}
		}
		contains(t, describe(t, string(file)), "UTF-16", "[Währung]")
	}
}

func TestSecretsInEveryCell(t *testing.T) {
	for _, separator := range []string{";", ",", "\t", "|"} {
		for _, s := range secrets {
			if strings.Contains(s, separator) {
				continue
			}
			row := strings.Join([]string{s, "Datum " + s, s + "-" + s, `"` + s + `"`}, separator)
			describe(t, strings.Repeat(row+"\n", 30))
		}
	}
}

const space = "urn:iso:std:iso:20022:tech:xsd:camt.053.001.08"

func TestCAMT(t *testing.T) {
	entry := `<Ntry geheim="Anna"><Amt Ccy="CHF">1234.55</Amt><CdtDbtInd>DBIT</CdtDbtInd><BookgDt><Dt>2026-03-17</Dt></BookgDt>
		<NtryDtls><TxDtls><Refs><EndToEndId>RF18 4711</EndToEndId></Refs></TxDtls><TxDtls><Nm>Anna Müller</Nm><Cd>GEHEIM</Cd></TxDtls></NtryDtls></Ntry>`
	file := `<?xml version="1.0" encoding="UTF-8"?><!-- Muster --><Document xmlns="` + space + `" xmlns:m="urn:Muster"><BkToCstmrStmt><Stmt>` +
		entry + entry + `<Muster4711>x</Muster4711><m:Muster m:Anna="geheim">Zahnarzt</m:Muster></Stmt></BkToCstmrStmt></Document>`
	report := describe(t, file)
	contains(t, report, "["+space+"] 1 times, [other] 1 times",
		"/Document/BkToCstmrStmt/Stmt/Ntry: 2, at most 2 in one parent", "/Ntry/NtryDtls/TxDtls: 4, at most 2 in one parent",
		"content: [9999.99] 2 times\n    attribute Ccy: [CHF] 2 times", "content: [DBIT] 2 times", "content: [9999-99-99] 2 times",
		"content: [x99 9999] 2 times", "/Stmt/x: 2")

	// Without the namespace of ISO 20022, names could be anything.
	contains(t, describe(t, `<Muster><Anna geheim="4711">Müller</Anna></Muster>`), "/x/x: 1", "attribute x: [9999] 1 times")
	contains(t, describe(t, "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><a>M\xfcller</a>"), "Windows-1252", "content: [x]")
}

func TestRefused(t *testing.T) {
	deep := strings.Repeat("<a>", maxDepth+1)
	for name, c := range map[string]struct {
		file string
		want error
	}{
		"empty":    {" \n", ErrFormat},
		"binary":   {"PK\x03\x04\x00\x00", ErrFormat},
		"prose":    {"Anna Muster\nBeispielweg", ErrFormat},
		"PDF":      {"%PDF-1.7 Muster", pdftext.ErrDamaged},
		"large":    {strings.Repeat("a;b\n", MaxBytes/4+1), ErrTooLarge},
		"columns":  {strings.Repeat(";", maxColumns), ErrComplex},
		"depth":    {deep, ErrComplex},
		"damaged":  {"<Muster><Anna></Muster>", nil},
		"cut":      {"<Muster><Anna>", nil},
		"entities": {`<!DOCTYPE a [<!ENTITY geheim SYSTEM "file:///etc/passwd">]><a>&geheim;</a>`, nil},
	} {
		report, err := Describe(t.Context(), strings.NewReader(c.file))
		if err == nil || report != "" || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %q, %v", name, report, err)
			continue
		}
		noSecrets(t, err.Error())
	}
}

func TestOrder(t *testing.T) {
	for value, want := range map[string]string{"13.01.2026": "day first", "01/13/26": "month first", "01.02.2026": "", "2026-01-13": "", "5.6.2026": "", "x": ""} {
		if got := order(value); got != want {
			t.Errorf("%s: %q, want %q", value, got, want)
		}
	}
}

var inserted = regexp.MustCompile(`<hard space>|<line break>| \(cut\)`)

// FuzzMask checks that only x, 9 and punctuation remain of unknown values.
func FuzzMask(f *testing.F) {
	for _, s := range append(secrets, "Saldo Anna", "a\u0301b", "٣٤", "Ⅻ", "x\ny\u00a0z", strings.Repeat("a1", 100)) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, value string) {
		masked := mask(value)
		if known(strings.TrimSpace(value)) {
			return
		}
		for _, r := range inserted.ReplaceAllString(masked, "") {
			if unicode.IsLetter(r) && r != 'x' || unicode.IsNumber(r) && r != '9' || !strings.ContainsRune("x9… ?.,:;'’-−+/()*\"|", r) {
				t.Fatalf("%q became %q", value, masked)
			}
		}
		if len([]rune(masked)) > 20*maxPattern {
			t.Fatalf("%d characters", len(masked))
		}
	})
}

func FuzzDescribe(f *testing.F) {
	f.Add([]byte(table))
	f.Add([]byte(`<Document xmlns="` + space + `"><Cd>BOOK</Cd></Document>`))
	f.Add([]byte("\xff\xfea\x00;\x00"))
	f.Fuzz(func(t *testing.T, file []byte) {
		report, err := Describe(t.Context(), strings.NewReader(string(file)))
		if (err == nil) == (report == "") {
			t.Fatalf("%q, %v", report, err)
		}
	})
}
