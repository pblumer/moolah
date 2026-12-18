package settings

import (
	"os"
	"slices"
	"testing"
)

func TestValidate(t *testing.T) {
	valid := Settings{Locale: "de", TimeZone: "Europe/Zurich", Currency: "CHF", FiscalYearStartMonth: 1}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Settings){
		"no locale":      func(s *Settings) { s.Locale = "" },
		"unknown locale": func(s *Settings) { s.Locale = "fr" },
		"no zone":        func(s *Settings) { s.TimeZone = "" },
		"local zone":     func(s *Settings) { s.TimeZone = "Local" },
		"unknown zone":   func(s *Settings) { s.TimeZone = "Europe/Nowhere" },
		"path as zone":   func(s *Settings) { s.TimeZone = "../../etc/passwd" },
		"no currency":    func(s *Settings) { s.Currency = "" },
		"lower case":     func(s *Settings) { s.Currency = "chf" },
		"month 0":        func(s *Settings) { s.FiscalYearStartMonth = 0 },
		"month 13":       func(s *Settings) { s.FiscalYearStartMonth = 13 },
	} {
		s := valid
		change(&s)
		if s.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestCurrencies(t *testing.T) {
	list := Currencies()
	if !slices.IsSorted(list) || len(slices.Compact(slices.Clone(list))) != len(list) {
		t.Error("not sorted or not unique")
	}
	for _, c := range list {
		if len(c) != 3 {
			t.Errorf("%q", c)
		}
	}
}

func TestLocalesHaveTexts(t *testing.T) {
	files, err := os.ReadDir("../../web/locales")
	if err != nil || len(files) != len(Locales) {
		t.Fatalf("%d catalogs, %d locales, %v", len(files), len(Locales), err)
	}
	for _, l := range Locales {
		if _, err := os.Stat("../../web/locales/" + l + ".json"); err != nil {
			t.Error(err)
		}
	}
}
