package app_test

import (
	"bytes"
	"testing"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine/postgres"
)

func TestCSVExport(t *testing.T) {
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
