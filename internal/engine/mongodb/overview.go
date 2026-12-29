package mongodb

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/outofstack/rilo/internal/engine"
)

const (
	commandStats = `{ dbStats: 1, scale: 1024 }`
	// This needs the privilege viewUser on every database.
	commandUsers = `{ usersInfo: { forAllDBs: true } }`
	// Without a list of every database, this returns the roles of one.
	commandRoles = `{ rolesInfo: 1 }`
)

// account is a user or a role. Its database is where it was created.
type account struct {
	User, Role, DB string
	Roles          []account
}

// Overview lists the size of the database, the users of the server and the roles that someone created.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	stats, err := c.client.Database(c.database).RunCommand(ctx, prepare(commandStats)).Raw()
	number := func(name string) string {
		n, _ := stats.Lookup(name).AsInt64OK()
		return strconv.FormatInt(n, 10)
	}
	sections := []engine.Section{section(ctx, "Database", err,
		"name,collections,views,documents,data KB,storage KB,indexes,index KB",
		[][]string{{c.database, number("collections"), number("views"), number("objects"), number("dataSize"),
			number("storageSize"), number("indexes"), number("indexSize")}})}

	var reply struct{ Users []account }
	err = c.client.Database(admin).RunCommand(ctx, prepare(commandUsers)).Decode(&reply)
	rows := make([][]string, len(reply.Users))
	for i, u := range reply.Users {
		rows[i] = []string{u.User, u.DB, join(u.Roles)}
	}
	sections = append(sections, section(ctx, "Users", err, "name,database,roles", rows))

	var roles [][]string
	for _, database := range slices.Compact([]string{admin, c.database}) {
		var reply struct{ Roles []account }
		if err = c.client.Database(database).RunCommand(ctx, prepare(commandRoles)).Decode(&reply); err != nil {
			break
		}
		for _, r := range reply.Roles {
			roles = append(roles, []string{r.Role, r.DB, join(r.Roles)})
		}
	}
	return append(sections, section(ctx, "Roles", err, "name,database,inherits", roles))
}

func section(ctx context.Context, name string, err error, columns string, rows [][]string) engine.Section {
	s := engine.Section{Name: name}
	if err != nil {
		s.Error = sentence(describe(ctx, err))
		return s
	}
	for column := range strings.SplitSeq(columns, ",") {
		s.Result.Columns = append(s.Result.Columns, engine.Column{Name: column})
	}
	preview := engine.NewPreview(500)
	for _, row := range rows {
		cells := make([]*string, len(row))
		for i := range row {
			cells[i] = &row[i]
		}
		if !preview.Keep(&s.Result, cells) {
			break
		}
	}
	return s
}

func join(roles []account) string {
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = r.Role + " @ " + r.DB
	}
	return strings.Join(names, ", ")
}
