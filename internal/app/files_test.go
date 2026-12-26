package app_test

import (
	"bytes"
	"testing"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine/postgres"
)

func TestCSVExport(t *testing.T) {
	t.Parallel()
	number, formula, spaced := "-5", "=1+1", " -A1"
	r := postgres.Result{
		Columns: []postgres.Column{{Name: "x"}},
		Rows:    [][]*string{{&number}, {nil}, {&formula}, {&spaced}},
	}
	var out bytes.Buffer
	if err := app.ExportRows(&out, r, "csv"); err != nil {
		t.Fatal(err)
	}
	if want := "x\n-5\n\"\"\n'=1+1\n' -A1\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

func TestJSONLinesExport(t *testing.T) {
	t.Parallel()
	label, empty, number := "a\nb", "", "12345678901234567890.1200"
	result := postgres.Result{
		Columns: []postgres.Column{{Name: "value"}, {Name: "label"}},
		Rows:    [][]*string{{&number, &label}, {nil, &empty}},
	}
	var out bytes.Buffer
	if err := app.ExportRows(&out, result, "jsonl"); err != nil {
		t.Fatal(err)
	}
	const want = `{"label":"a\nb","value":"12345678901234567890.1200"}
{"label":"","value":null}
`
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}
