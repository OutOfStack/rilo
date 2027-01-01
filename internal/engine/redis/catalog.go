package redis

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/outofstack/rilo/internal/engine"
)

var errKeyMissing = errors.New("key no longer exists. Refresh the list")

// maxKeys bounds the object list. The limit in engines.ts must match.
const maxKeys = 10_000

// typeHash is the type of keys that have fields.
const typeHash = "hash"

// The commands that count the elements of a key.
var counts = map[string]string{
	"string": "STRLEN ?", "list": "LLEN ?", "set": "SCARD ?", "zset": "ZCARD ?", typeHash: "HLEN ?", "stream": "XLEN ?",
}

// Catalog lists keys that match the pattern of the advanced file, grouped by the text before their first colon.
// The columns of a hash are the names of its fields.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	root := "db" + c.database
	seen := make(map[string]bool)
	var keys []string
	for cursor := ""; cursor != "0" && len(keys) < maxKeys; {
		page, err := c.ask(ctx, command(commandKeys, cmp.Or(cursor, "0"), c.target.Redis.KeyPattern))
		if err != nil {
			return nil, c.metadataError(ctx, err)
		}
		if len(page.items) != 2 {
			return nil, errProtocol
		}
		cursor = page.items[0].text
		for _, key := range page.items[1].items {
			// The server can return a key more than once.
			if !seen[key.text] && len(keys) < maxKeys {
				seen[key.text] = true
				keys = append(keys, key.text)
			}
		}
	}
	var list []engine.Relation
	// A page of SCAN can hold few keys or none. Batches need fewer requests and still bound what the server buffers.
	for batch := range slices.Chunk(keys, 1000) {
		found, err := c.relations(ctx, root, batch)
		if err != nil {
			return nil, c.metadataError(ctx, err)
		}
		list = append(list, found...)
	}
	if len(list) == 0 {
		// An empty database is one row without a name.
		return []engine.Relation{{Schema: root}}, nil
	}
	slices.SortFunc(list, func(a, b engine.Relation) int {
		if (a.Schema == root) != (b.Schema == root) {
			if a.Schema == root {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Schema, b.Schema), cmp.Compare(a.Name, b.Name))
	})
	return list, nil
}

// relations reads the types of keys and the fields of hashes. It leaves out keys that expired in the meantime.
func (c *Conn) relations(ctx context.Context, root string, keys []string) ([]engine.Relation, error) {
	types, err := c.each(ctx, commandType, keys)
	if err != nil {
		return nil, err
	}
	var list []engine.Relation
	var hashes []string
	var at []int
	for i, key := range keys {
		kind := types[i].text
		if types[i].kind == kindError {
			kind = "key" // The user may not read it.
		}
		if kind == "none" {
			continue
		}
		schema := root
		if prefix, _, ok := strings.Cut(key, ":"); ok {
			schema = nameOf(prefix + ":")
		}
		if kind == typeHash {
			hashes, at = append(hashes, key), append(at, len(list))
		}
		list = append(list, engine.Relation{Schema: schema, Name: nameOf(key), Kind: kind, Columns: []string{}})
	}
	fields, err := c.each(ctx, commandFields, hashes)
	for i, r := range fields {
		list[at[i]].Columns = names(r)
	}
	return list, err
}

// each sends the same command for every key or name.
func (c *Conn) each(ctx context.Context, fixed string, keys []string) ([]reply, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	commands := make([][]string, len(keys))
	for i, key := range keys {
		commands[i] = command(fixed, key)
	}
	return c.exchange(ctx, commands...)
}

// names returns the sorted fields of a hash. The server picks at most 50 of them and sends no values.
func names(r reply) []string {
	list := make([]string, 0, len(r.items))
	for _, item := range r.items {
		list = append(list, nameOf(item.text))
	}
	slices.Sort(list)
	return list
}

// Details reads the fields of a hash, and the type, expiry and size of any key.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	// The page joins these lists and fails on null.
	d := engine.Details{Names: []string{}, Columns: []string{}, Constraints: []string{}}
	key := keyOf(obj.Name)
	found, err := c.ask(ctx, command(commandType, key))
	if err != nil {
		return d, c.metadataError(ctx, err)
	}
	kind := found.text
	if kind == "none" {
		return d, errKeyMissing
	}
	commands := [][]string{command(commandExpiry, key), command(commandEncoding, key), command(commandMemory, key)}
	if count, ok := counts[kind]; ok {
		commands = append(commands, command(count, key))
	}
	if kind == typeHash {
		commands = append(commands, command(commandFields, key))
	}
	replies, err := c.exchange(ctx, commands...)
	if err != nil {
		return d, c.metadataError(ctx, err)
	}
	d.Fields = []string{kind}
	d.Indexes = []string{"Type: " + kind}
	for i, label := range []string{"Expires", "Encoding", "Memory", "Length"} {
		// The user may not run every command.
		if i >= len(replies) || replies[i].kind == kindError || replies[i].kind == kindNull {
			continue
		}
		value := replies[i].text
		switch label {
		case "Expires":
			value = expiry(value)
		case "Memory":
			value += " bytes"
		}
		d.Indexes = append(d.Indexes, label+": "+value)
	}
	if kind == typeHash {
		d.Names = names(replies[len(replies)-1])
		d.Fields, d.Columns = d.Names, d.Names
		if total, e := strconv.Atoi(replies[3].text); e == nil && total > len(d.Names) {
			d.Columns = append(d.Columns, fmt.Sprintf("… and %d more", total-len(d.Names)))
		}
	}
	return d, nil
}

// expiry turns the reply of PTTL into text.
func expiry(milliseconds string) string {
	n, err := strconv.ParseInt(milliseconds, 10, 64)
	if err != nil || n < 0 {
		return "never"
	}
	left := time.Duration(n) * time.Millisecond
	if left > time.Second {
		left = left.Round(time.Second)
	}
	return "in " + left.String()
}

// metadataError returns the message of a failed request of Rilo itself.
func (c *Conn) metadataError(ctx context.Context, err error) error {
	return errors.New(c.describe(ctx, err, false)) //nolint:err113 // The text comes from Redis.
}
