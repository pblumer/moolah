package charset

import "testing"

func TestDecode(t *testing.T) {
	if len(windows1252) != 32 {
		t.Fatal(len(windows1252))
	}
	for in, want := range map[string]string{
		"a;b":                          "a;b",
		"M\xfcller 1\x92000 \x80 \x9f": "Müller 1’000 € Ÿ",
		"Müller":                       "Müller",
		"\xef\xbb\xbfMüller\xff":       "Müller\uFFFD",
		"\xff\xfeM\x00\xfc\x00":        "Mü",
		"\xfe\xff\x00M\x00\xfc\x00":    "Mü",
		"\xff\xfe":                     "",
		"":                             "",
	} {
		if got, _ := Decode([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
