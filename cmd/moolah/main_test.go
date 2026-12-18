package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(t.Context(), []string{"version"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "commit") {
		t.Fatalf("unexpected output %q", out.String())
	}
}

func TestInvalidUsage(t *testing.T) {
	for _, args := range [][]string{
		{"unknown"}, {""}, {"serve", "extra"}, {"serve", "--listen", "0.0.0.0"}, {"--port", "x"},
	} {
		var out, errOut bytes.Buffer
		if err := run(t.Context(), args, &out, &errOut); !errors.Is(err, errUsage) {
			t.Errorf("%q: err = %v, want usage error", args, err)
		}
		if errOut.Len() == 0 {
			t.Errorf("%q: no explanation printed", args)
		}
	}
}
