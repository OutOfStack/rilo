package app_test

import (
	"bytes"
	"testing"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
)

func Test_Indent(t *testing.T) {
	t.Parallel()
	a := app.New(profiles.Store{Dir: t.TempDir()})
	for text, want := range map[string]string{
		`{"id":12345678901234567890,"id":1.0}`: "{\n  \"id\": 12345678901234567890,\n  \"id\": 1.0\n}",
		"{1,2}":                                "{1,2}",
		"[1] and more":                         "[1] and more",
		" 1":                                   " 1",
		"":                                     "",
	} {
		if got := a.Indent(text); got != want {
			t.Fatalf("%q: %q", text, got)
		}
	}
}

func TestCSVExport(t *testing.T) {
	t.Parallel()
	number, formula, spaced := "-5", "=1+1", " -A1"
	r := engine.Result{
		Columns: []engine.Column{{Name: "x"}},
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
	result := engine.Result{
		Columns: []engine.Column{{Name: "value"}, {Name: "label"}},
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
