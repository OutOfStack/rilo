package redis

import (
	"context"
	"strings"
	"time"

	"github.com/outofstack/rilo/internal/engine"
)

// The lines of INFO that describe the server.
var serverInfo = strings.Fields(`redis_version valkey_version redis_mode os uptime_in_seconds role connected_clients used_memory_human
 maxmemory_human maxmemory_policy aof_enabled rdb_last_bgsave_status`)

// Activity lists the clients of the connected server.
func (c *Conn) Activity(ctx context.Context) (out engine.Outcome) {
	start := time.Now()
	r, err := c.ask(ctx, command(commandClients))
	if err != nil {
		out.Error = c.describe(ctx, err, false)
		return out
	}
	columns := "id,user,addr,name,db,age,idle,cmd"
	var rows [][]string
	for line := range strings.Lines(r.text) {
		rows = append(rows, pick(pairs(strings.Fields(line), "="), strings.Split(columns, ",")))
	}
	out.Results = []engine.Result{table(columns, rows)}
	out.Elapsed = time.Since(start).Milliseconds()
	return out
}

// Overview describes the server, its databases, users and modules.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	info, err := c.ask(ctx, command(commandInfo))
	lines := strings.Split(strings.ReplaceAll(info.text, "\r", ""), "\n")
	values := pairs(lines, ":")
	var server, databases [][]string
	for _, name := range serverInfo {
		if value, ok := values[name]; ok {
			server = append(server, []string{name, value})
		}
	}
	for _, line := range lines {
		name, value, _ := strings.Cut(line, ":")
		if stats := pairs(strings.Split(value, ","), "="); stats["keys"] != "" && strings.HasPrefix(name, "db") {
			databases = append(databases, append([]string{name}, pick(stats, []string{"keys", "expires"})...))
		}
	}
	sections := []engine.Section{
		c.section(ctx, "Server", err, "property,value", server),
		c.section(ctx, "Databases", err, "name,keys,keys that expire", databases),
	}
	users, err := c.users(ctx)
	sections = append(sections, c.section(ctx, "Users", err, "name,flags,commands,keys,channels", users))

	list, err := c.ask(ctx, command(commandModules))
	modules := make([][]string, 0, len(list.items))
	for _, m := range list.items {
		f := m.fields()
		modules = append(modules, []string{f["name"].text, f["ver"].text})
	}
	return append(sections, c.section(ctx, "Modules", err, "name,version", modules))
}

// users leaves out the hashes of the passwords.
func (c *Conn) users(ctx context.Context) ([][]string, error) {
	list, err := c.ask(ctx, command(commandUsers))
	if err != nil {
		return nil, err
	}
	names := make([]string, len(list.items))
	for i, item := range list.items {
		names[i] = item.text
	}
	users, err := c.each(ctx, commandUser, names)
	if err != nil {
		return nil, err
	}
	rows := make([][]string, len(users))
	for i, user := range users {
		if user.kind == kindError {
			return nil, serverError(user.text)
		}
		f := user.fields()
		var flags []string
		for _, flag := range f["flags"].items {
			flags = append(flags, flag.text)
		}
		rows[i] = []string{names[i], strings.Join(flags, ", "), f["commands"].text, f["keys"].text, f["channels"].text}
	}
	return rows, nil
}

func (c *Conn) section(ctx context.Context, name string, err error, columns string, rows [][]string) engine.Section {
	if err != nil {
		return engine.Section{Name: name, Error: c.describe(ctx, err, false)}
	}
	return engine.Section{Name: name, Result: table(columns, rows)}
}

func table(columns string, rows [][]string) engine.Result {
	for _, row := range rows {
		for i, value := range row {
			row[i] = printable(value)
		}
	}
	return engine.Table(columns, rows)
}

// pairs splits each text at the separator into a name and a value.
func pairs(list []string, separator string) map[string]string {
	m := make(map[string]string, len(list))
	for _, text := range list {
		if name, value, ok := strings.Cut(text, separator); ok {
			m[name] = value
		}
	}
	return m
}

func pick(m map[string]string, names []string) []string {
	row := make([]string, len(names))
	for i, name := range names {
		row[i] = m[name]
	}
	return row
}
