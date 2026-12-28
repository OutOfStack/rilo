package mongodb

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	errNotCommand = errors.New(`enter a command such as { find: "items", filter: {} }. Shell methods such as db.items.find() do not work`)
	errEmpty      = errors.New("the command is empty")
	errSyntax     = errors.New("invalid command")
	errDatabase   = errors.New("$db must be the name of a database")
)

// Text, comments, keys without quotes and commas before a closing bracket.
var relaxed = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|//[^\n]*|/\*(?s:.*?)\*/|[\p{L}_$][\p{L}\p{N}_$]*\s*:|,(?:\s|//[^\n]*\n|/\*(?s:.*?)\*/)*[}\]]`)

var doubleQuoted = strings.NewReplacer(`\\`, `\\`, `\"`, `\"`, `\'`, `'`, `"`, `\"`)

// strict turns the notation of the shell and the MongoDB manual into JSON. Line numbers stay the same.
func strict(text string) string {
	return relaxed.ReplaceAllStringFunc(text, func(token string) string {
		lines := strings.Repeat("\n", strings.Count(token, "\n"))
		switch token[0] {
		case '"':
			return token
		case '\'':
			return `"` + doubleQuoted.Replace(token[1:len(token)-1]) + `"`
		case '/':
			return " " + lines
		case ',':
			return lines + token[len(token)-1:]
		default:
			return `"` + strings.TrimSpace(token[:len(token)-1]) + `"` + lines + ":"
		}
	})
}

// parse reads one Extended JSON command.
func parse(text string) (bson.D, error) {
	text = strings.TrimSuffix(strings.TrimSpace(strict(text)), ";")
	if !strings.HasPrefix(text, "{") {
		return nil, errNotCommand
	}
	// The driver ignores whatever follows the first object. This also refuses a key that is given twice.
	value := jsontext.Value(text)
	if err := value.Format(); err != nil {
		if e, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
			line := 1 + strings.Count(text[:min(int(e.ByteOffset), len(text))], "\n")
			return nil, fmt.Errorf("%w. Line %d: %w", errSyntax, line, e.Err)
		}
		return nil, fmt.Errorf("%w: %w", errSyntax, err)
	}
	var command bson.D
	if err := bson.UnmarshalExtJSON([]byte(text), false, &command); err != nil {
		return nil, fmt.Errorf("%w: %w", errSyntax, err)
	}
	if len(command) == 0 {
		return nil, errEmpty
	}
	return command, nil
}

// prepare parses one of Rilo's own commands.
func prepare(text string) bson.D {
	command, err := parse(text)
	if err != nil {
		panic(err) // The text is a constant.
	}
	return command
}

// prepareFor also sets the collection that the command reads.
func prepareFor(collection, text string) bson.D {
	command := prepare(text)
	command[0].Value = collection
	return command
}

func field(d bson.D, name string) (any, bool) {
	for _, e := range d {
		if e.Key == name {
			return e.Value, true
		}
	}
	return nil, false
}

// These only read. A name outside the list may write, also one that a newer server adds.
var reads = map[string]bool{
	aggregate: true, "buildInfo": true, "collStats": true, "connectionStatus": true, "count": true, "currentOp": true,
	"dataSize": true, "dbStats": true, "distinct": true, "explain": true, "find": true, "getParameter": true, "hello": true,
	"hostInfo": true, "listCollections": true, "listCommands": true, "listDatabases": true, "listIndexes": true, "ping": true,
	"rolesInfo": true, "serverStatus": true, "top": true, "usersInfo": true,
}

// writes reports whether a command can change data. The two stages that write are found at any depth.
func writes(command bson.D) bool { return !reads[command[0].Key] || hasWriteStage(command) }

func hasWriteStage(value any) bool {
	switch v := value.(type) {
	case bson.D:
		for _, e := range v {
			if e.Key == "$out" || e.Key == "$merge" || hasWriteStage(e.Value) {
				return true
			}
		}
	case bson.A:
		return slices.ContainsFunc(v, hasWriteStage)
	}
	return false
}
