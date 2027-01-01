package redis

import (
	"maps"
	"slices"
)

// ParseForTest splits a command and reports whether read-only mode allows it and whether it never works.
func ParseForTest(text string) (args []string, allowed, refused bool, err error) {
	if args, err = parse(text); err != nil {
		return nil, false, false, err
	}
	return args, in(reads, args), in(unusable, args), nil
}

// NameForTest returns the name of a key in the object list, and the key that the name stands for.
func NameForTest(key string) (string, string) {
	name := nameOf(key)
	return name, keyOf(name)
}

// ReadsForTest lists the commands that read-only mode allows.
func ReadsForTest() []string {
	return slices.Collect(maps.Keys(reads))
}
