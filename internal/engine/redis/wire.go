package redis

import (
	"bufio"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
)

var (
	errProtocol = errors.New("the server sent an invalid reply")
	errDepth    = errors.New("the reply is nested too deeply")
)

// Kinds of replies. Others that the protocol has are turned into these.
const (
	kindText    = '$'
	kindStatus  = '+'
	kindLines   = '=' // Text that the server formatted for people.
	kindInteger = ':'
	kindDouble  = ','
	kindBoolean = '#'
	kindNull    = '_'
	kindError   = '-'
	kindArray   = '*'
	kindMap     = '%'
)

// maxDepth is far above what commands return. A script can return any depth.
const maxDepth = 100

// reply is one value of RESP3. go-redis would lose the order of maps, hold a whole reply in memory and not stop a blocked read.
type reply struct {
	kind  byte
	text  string
	items []reply // In a map, each key comes before its value.
}

// wire speaks RESP3, the protocol of Redis 6 and newer.
type wire struct {
	net.Conn
	in *bufio.Reader
}

func (w *wire) send(commands ...[]string) error {
	var out []byte
	for _, args := range commands {
		out = append(strconv.AppendInt(append(out, '*'), int64(len(args)), 10), '\r', '\n')
		for _, arg := range args {
			out = append(strconv.AppendInt(append(out, '$'), int64(len(arg)), 10), '\r', '\n')
			out = append(append(out, arg...), '\r', '\n')
		}
	}
	_, err := w.Write(out)
	return err
}

// head reads a single value, or only the kind of an array or map and the number of values that follow.
func (w *wire) head(keep bool) (r reply, count int, err error) {
	line, err := w.in.ReadString('\n')
	if err != nil {
		return r, 0, err
	}
	if len(line) < 3 || !strings.HasSuffix(line, "\r\n") {
		return r, 0, errProtocol
	}
	r.kind, r.text = line[0], line[1:len(line)-2]
	switch r.kind {
	case kindStatus, kindError, kindInteger, kindDouble, kindNull:
		return r, 0, nil
	case '(':
		r.kind = kindInteger
		return r, 0, nil
	case kindBoolean:
		r.text = strconv.FormatBool(r.text == "t")
		return r, 0, nil
	}
	count, err = strconv.Atoi(r.text)
	if err != nil || count < -1 {
		return r, 0, errProtocol
	}
	if count == -1 {
		return reply{kind: kindNull}, 0, nil
	}
	switch r.kind {
	case kindArray, '~', '>':
		r.kind = kindArray
		return r, count, nil
	case kindMap, '|':
		return r, 2 * count, nil
	case kindText, kindLines, '!':
		r.text, err = w.text(count, keep)
		if r.kind == '!' {
			r.kind = kindError
		} else if r.kind == kindLines && keep && err == nil {
			_, r.text, _ = strings.Cut(r.text, ":") // The format, such as txt.
		}
		return r, 0, err
	}
	return r, 0, errProtocol
}

// text reads size bytes. It does not reserve memory for a size that only the server claims.
func (w *wire) text(size int, keep bool) (string, error) {
	var b strings.Builder
	out := io.Discard
	if keep {
		out = &b
	}
	if _, err := io.CopyN(out, w.in, int64(size)); err != nil {
		return "", err
	}
	end := make([]byte, 2)
	_, err := io.ReadFull(w.in, end)
	if err == nil && string(end) != "\r\n" {
		err = errProtocol
	}
	return b.String(), err
}

// top reads the start of the next answer. Messages that the server sends by itself are not answers.
func (w *wire) top() (reply, int, error) {
	for {
		next, err := w.in.Peek(1)
		if err != nil {
			return reply{}, 0, err
		}
		if next[0] != '>' && next[0] != '|' {
			return w.head(true)
		}
		r, count, err := w.head(false)
		if err == nil {
			_, err = w.items(r, count, false, 0)
		}
		if err != nil {
			return reply{}, 0, err
		}
	}
}

// answer reads the next answer as a whole.
func (w *wire) answer() (reply, error) {
	r, count, err := w.top()
	if err != nil {
		return r, err
	}
	return w.items(r, count, true, 0)
}

// value reads any value, or skips it unless keep is set. Attributes before the value are not part of it.
func (w *wire) value(keep bool, depth int) (reply, error) {
	r, count, err := w.head(keep)
	for err == nil && r.kind == '|' {
		if _, err = w.items(r, count, false, depth); err == nil {
			r, count, err = w.head(keep)
		}
	}
	if err != nil {
		return r, err
	}
	return w.items(r, count, keep, depth)
}

func (w *wire) items(r reply, count int, keep bool, depth int) (reply, error) {
	if count > 0 && depth == maxDepth {
		return r, errDepth
	}
	for range count {
		item, err := w.value(keep, depth+1)
		if err != nil {
			return r, err
		}
		if keep {
			r.items = append(r.items, item)
		}
	}
	return r, nil
}

// fields returns a map with text as keys.
func (r reply) fields() map[string]reply {
	m := make(map[string]reply, len(r.items)/2)
	for i := 0; i+1 < len(r.items); i += 2 {
		m[r.items[i].text] = r.items[i+1]
	}
	return m
}

// cell returns what the grid shows, which is nil for null and JSON for arrays and maps.
func (r reply) cell() *string {
	var s string
	switch r.kind {
	case kindNull:
		return nil
	case kindArray, kindMap:
		s = string(r.json(nil))
	case kindError:
		s = "(error) " + printable(r.text)
	default:
		s = printable(r.text)
	}
	return &s
}

func (r reply) json(b []byte) []byte {
	switch r.kind {
	case kindNull:
		return append(b, "null"...)
	case kindArray:
		b = append(b, '[')
		for i, item := range r.items {
			if i > 0 {
				b = append(b, ',')
			}
			b = item.json(b)
		}
		return append(b, ']')
	case kindMap:
		b = append(b, '{')
		for i, item := range r.items {
			switch {
			case i%2 == 1:
				b = item.json(append(b, ':'))
				continue
			case i > 0:
				b = append(b, ',')
			}
			name := "null"
			if s := item.cell(); s != nil {
				name = *s
			}
			b = quoteJSON(b, name)
		}
		return append(b, '}')
	case kindInteger, kindDouble, kindBoolean:
		// JSON has no inf and nan.
		if jsontext.Value(r.text).IsValid() {
			return append(b, r.text...)
		}
	}
	return quoteJSON(b, *r.cell())
}

func quoteJSON(b []byte, s string) []byte {
	b, _ = jsontext.AppendQuote(b, s) // Only invalid UTF-8 is an error, and printable leaves none.
	return b
}

// typeName describes a value in the header of its column.
func (r reply) typeName() string {
	switch r.kind {
	case kindInteger:
		return "integer"
	case kindDouble:
		return "double"
	case kindBoolean:
		return "boolean"
	case kindArray:
		return "array"
	case kindMap:
		return "map"
	case kindNull:
		return ""
	default:
		return "string"
	}
}
