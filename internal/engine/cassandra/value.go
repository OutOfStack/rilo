package cassandra

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
	"github.com/jackc/pgx/v5"
)

var errValue = errors.New("could not read a value of the result")

const (
	null     = "null"
	typeText = "text"
)

// cell receives one value as text. A nil text is NULL.
type cell struct{ text *string }

// UnmarshalCQL implements gocql.Unmarshaler.
func (c *cell) UnmarshalCQL(info gocql.TypeInfo, data []byte) error {
	c.text = nil
	if data == nil {
		return nil
	}
	text, err := format(info, data)
	c.text = &text
	return err
}

// literal returns the value as part of a larger one, such as a tuple.
func (c *cell) literal(info gocql.TypeInfo) string {
	if c.text == nil {
		return null
	}
	return literal(info, *c.text)
}

// literal quotes the text of a value if CQL needs it.
func literal(info gocql.TypeInfo, text string) string {
	switch info.Type() { //nolint:exhaustive // The others need no quotes.
	case gocql.TypeAscii, gocql.TypeText, gocql.TypeVarchar, gocql.TypeInet, gocql.TypeDate, gocql.TypeTime, gocql.TypeTimestamp:
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	}
	return text
}

// format returns a value as CQL writes it, but without quotes around it.
func format(info gocql.TypeInfo, data []byte) (string, error) {
	switch t := info.(type) {
	case gocql.CollectionType:
		return collection(t, data)
	case gocql.TupleTypeInfo:
		parts := make([]string, len(t.Elems))
		for i, kind := range t.Elems {
			var err error
			if parts[i], data, err = field(kind, data); err != nil {
				return "", err
			}
		}
		return tuple(parts), nil
	case gocql.UDTTypeInfo:
		parts := make([]string, len(t.Elements))
		for i, f := range t.Elements {
			value, rest, err := field(f.Type, data)
			if err != nil {
				return "", err
			}
			data = rest
			parts[i] = pgx.Identifier{f.Name}.Sanitize() + ": " + value
		}
		return "{" + strings.Join(parts, ", ") + "}", nil
	case gocql.VectorType:
		return vector(t, data)
	}
	return scalar(info, data)
}

func tuple(parts []string) string { return "(" + strings.Join(parts, ", ") + ")" }

// field reads a value after its length. Tuples and user types can end before the last fields, which are then null.
func field(info gocql.TypeInfo, data []byte) (value string, rest []byte, err error) {
	if len(data) == 0 {
		return null, nil, nil
	}
	if len(data) < 4 {
		return "", nil, errValue
	}
	size := int(int32(binary.BigEndian.Uint32(data))) //nolint:gosec // A negative size is null.
	data = data[4:]
	if size < 0 {
		return null, data, nil
	}
	if size > len(data) {
		return "", nil, errValue
	}
	text, err := format(info, data[:size])
	return literal(info, text), data[size:], err
}

func collection(t gocql.CollectionType, data []byte) (string, error) {
	if len(data) < 4 {
		return "", errValue
	}
	count := binary.BigEndian.Uint32(data)
	data = data[4:]
	var parts []string
	for range count {
		// Every value takes at least its length.
		if len(data) == 0 {
			return "", errValue
		}
		var key, value string
		var err error
		if t.Type() == gocql.TypeMap {
			if key, data, err = field(t.Key, data); err != nil {
				return "", err
			}
			key += ": "
		}
		if value, data, err = field(t.Elem, data); err != nil {
			return "", err
		}
		parts = append(parts, key+value)
	}
	list := strings.Join(parts, ", ")
	if t.Type() == gocql.TypeList {
		return "[" + list + "]", nil
	}
	return "{" + list + "}", nil
}

// vector lets the driver divide it, because the lengths in it depend on the type.
func vector(t gocql.VectorType, data []byte) (string, error) {
	var cells []cell
	if err := gocql.Unmarshal(t, data, &cells); err != nil {
		return "", errValue
	}
	parts := make([]string, len(cells))
	for i, c := range cells {
		parts[i] = c.literal(t.SubType)
	}
	return "[" + strings.Join(parts, ", ") + "]", nil
}

const timestamp = "2006-01-02 15:04:05.000-0700"

func scalar(info gocql.TypeInfo, data []byte) (string, error) {
	kind := info.Type()
	switch kind { //nolint:exhaustive // The rest follows below.
	case gocql.TypeAscii, gocql.TypeText, gocql.TypeVarchar:
		return strings.ToValidUTF8(string(data), "\uFFFD"), nil
	case gocql.TypeBlob:
		return "0x" + hex.EncodeToString(data), nil
	}
	// Old clients could store an empty value of any type. It is not NULL.
	if len(data) == 0 {
		return "", nil
	}
	switch kind { //nolint:exhaustive // The driver knows how to write the others.
	case gocql.TypeBoolean:
		return read(info, data, strconv.FormatBool)
	case gocql.TypeVarint, gocql.TypeDecimal:
		return read(info, data, func(v any) string { return fmt.Sprint(v) })
	case gocql.TypeFloat:
		return read(info, data, func(v float32) string { return float(float64(v), 32) })
	case gocql.TypeDouble:
		return read(info, data, func(v float64) string { return float(v, 64) })
	case gocql.TypeTimestamp:
		return read(info, data, func(v time.Time) string { return v.UTC().Format(timestamp) })
	case gocql.TypeTime:
		return read(info, data, func(v time.Duration) string { return time.Time{}.Add(v).Format("15:04:05.000000000") })
	case gocql.TypeDuration:
		return read(info, data, duration)
	}
	return read(info, data, func(v string) string { return v })
}

func read[T any](info gocql.TypeInfo, data []byte, write func(T) string) (string, error) {
	var v T
	err := gocql.Unmarshal(info, data, &v)
	return write(v), err
}

func float(v float64, size int) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 0):
		return strings.TrimPrefix(strconv.FormatFloat(v, 'f', -1, size)+"inity", "+")
	case v != 0 && (math.Abs(v) < 1e-6 || math.Abs(v) >= 1e21):
		return strconv.FormatFloat(v, 'e', -1, size)
	}
	return strconv.FormatFloat(v, 'f', -1, size)
}

var units = []struct {
	name string
	size int64
}{{"h", 3_600_000_000_000}, {"m", 60_000_000_000}, {"s", 1_000_000_000}, {"ms", 1_000_000}, {"us", 1000}, {"ns", 1}}

func duration(d gocql.Duration) string {
	var text strings.Builder
	// All parts have the same sign.
	if d.Months < 0 || d.Days < 0 || d.Nanoseconds < 0 {
		text.WriteByte('-')
	}
	add := func(n int64, unit string) {
		if n != 0 {
			text.WriteString(strings.TrimPrefix(strconv.FormatInt(n, 10), "-") + unit)
		}
	}
	add(int64(d.Months), "mo")
	add(int64(d.Days), "d")
	rest := d.Nanoseconds
	for _, unit := range units {
		add(rest/unit.size, unit.name)
		rest %= unit.size
	}
	if text.Len() == 0 {
		return "0s"
	}
	return text.String()
}

// typeName returns a type as CQL writes it.
func typeName(info gocql.TypeInfo) string {
	switch t := info.(type) {
	case gocql.CollectionType:
		if t.Type() == gocql.TypeMap {
			return "map<" + typeName(t.Key) + ", " + typeName(t.Elem) + ">"
		}
		return typeNames[t.Type()] + "<" + typeName(t.Elem) + ">"
	case gocql.TupleTypeInfo:
		parts := make([]string, len(t.Elems))
		for i, kind := range t.Elems {
			parts[i] = typeName(kind)
		}
		return "tuple<" + strings.Join(parts, ", ") + ">"
	case gocql.UDTTypeInfo:
		return t.Name
	case gocql.VectorType:
		return fmt.Sprintf("vector<%s, %d>", typeName(t.SubType), t.Dimensions)
	}
	return typeNames[info.Type()]
}

var typeNames = map[gocql.Type]string{
	gocql.TypeAscii: "ascii", gocql.TypeText: typeText, gocql.TypeVarchar: typeText, gocql.TypeBlob: "blob", gocql.TypeBoolean: "boolean",
	gocql.TypeTinyInt: "tinyint", gocql.TypeSmallInt: "smallint", gocql.TypeInt: "int", gocql.TypeBigInt: "bigint", gocql.TypeVarint: "varint",
	gocql.TypeCounter: "counter", gocql.TypeDecimal: "decimal", gocql.TypeFloat: "float", gocql.TypeDouble: "double",
	gocql.TypeDate: "date", gocql.TypeTime: "time", gocql.TypeTimestamp: "timestamp", gocql.TypeDuration: "duration",
	gocql.TypeUUID: "uuid", gocql.TypeTimeUUID: "timeuuid", gocql.TypeInet: "inet", gocql.TypeList: "list", gocql.TypeSet: "set",
}
