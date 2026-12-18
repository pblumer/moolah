package settings

import (
	"os"
	"strings"
	"testing"
)

func TestAppearance(t *testing.T) {
	css, err := os.ReadFile("../../web/static/style.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, theme := range Themes {
		if !strings.Contains(string(css), `[data-theme="`+theme+`"]`) {
			t.Errorf("no style for %s", theme)
		}
		for _, scheme := range Schemes {
			if err := (Appearance{theme, scheme}).Validate(); err != nil {
				t.Error(theme, scheme, err)
			}
		}
	}
	for _, a := range []Appearance{{}, {"mountains", ""}, {"", "dark"}, {"unknown", "dark"}, {"ledger", "Dark"}} {
		if a.Validate() == nil {
			t.Errorf("%+v accepted", a)
		}
	}
}
