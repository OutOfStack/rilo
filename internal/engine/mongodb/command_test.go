package mongodb_test

import (
	"context"
	"testing"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/engine/mongodb"
	"github.com/stretchr/testify/require"
)

func Test_Command_Notation(t *testing.T) {
	t.Parallel()
	const want = `{"find":"items","filter":{"a.b":{"$gt":{"$numberInt":"1"}},"s":"it's \"x\" // no, }","ok":true}}`
	for _, text := range []string{
		`{"find": "items", "filter": {"a.b": {"$gt": 1}, "s": "it's \"x\" // no, }", "ok": true}}`,
		`{ find: 'items', filter: { 'a.b': { $gt: 1 }, s: 'it\'s "x" // no, }', ok: true } };`,
		"{ // find: 'x'\n /* a: */ find : \"items\",\n filter: {\"a.b\": {$gt: 1,}, s: \"it's \\\"x\\\" // no, }\", ok : true, // last\n }, /* c */ }",
	} {
		got, _, err := mongodb.WritesForTest(text)
		require.NoError(t, err, text)
		//nolint:testifylint // JSONEq ignores the order.
		require.Equal(t, want, got, text)
	}
	for text, message := range map[string]string{
		`db.items.find()`:                        "Shell methods",
		`[1]`:                                    "enter a command",
		`{}`:                                     "empty",
		`{ find: "a" } { drop: "a" }`:            "Line 1",
		"{ find: 'a',\n\n filter: { x: nope } }": "Line 3",
		"{ find: 'a', /*\n*/ filter: {\n b: ObjectId('1') } }": "Line 3",
		`{ find: "a", find: "b" }`:                             "duplicate",
		`{ find: "a", filter: { _id: { $oid: "zz" } } }`:       "ObjectID",
		`{ find: "a" `: "Line 1",
	} {
		_, _, err := mongodb.WritesForTest(text)
		require.ErrorContains(t, err, message, text)
	}
}

func Test_Command_Writes(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		`{ find: "a" }`: false,
		`{ aggregate: "a", pipeline: [{ $match: { out: 1 } }] }`:                          false,
		`{ aggregate: "a", pipeline: [{ $out: "b" }] }`:                                   true,
		`{ aggregate: "a", pipeline: [{ "\u0024merge": { into: "b" } }] }`:                true,
		`{ explain: { aggregate: "a", pipeline: [{ $facet: { x: [{ $out: "b" }] } }] } }`: true,
		`{ insert: "a", documents: [] }`:                                                  true,
		`{ mapReduce: "a", out: "b" }`:                                                    true,
		`{ Find: "a" }`:                                                                   true,
		`{ somethingNew: 1 }`:                                                             true,
	} {
		_, got, err := mongodb.WritesForTest(text)
		require.NoError(t, err, text)
		require.Equal(t, want, got, text)
	}
}

// Without a client, sending the command would panic.
func Test_Run_CancelledBeforehand(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out := (&mongodb.Conn{}).Run(ctx, []string{`{ insert: "items", documents: [{}] }`}, engine.NewPreview(1), false)
	require.Equal(t, "Statement cancelled.", out.Error)
	require.Empty(t, out.Results)
}
