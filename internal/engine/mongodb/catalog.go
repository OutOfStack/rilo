package mongodb

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var errObjectMissing = errors.New("collection no longer exists. Refresh the list")

const (
	// The names leave the server without their values. The time limit is for views, which run their whole query.
	// It excludes the network, so that a distant server still answers.
	// ponytail: the first 20 documents and top-level fields only. Others are not suggested.
	commandFieldNames = `{ aggregate: "", cursor: {}, maxTimeMS: 1000, pipeline: [
 { $limit: 20 },
 { $project: { _id: 0, names: { $map: { input: { $objectToArray: "$$ROOT" }, in: "$$this.k" } } } },
] }`
	commandFieldTypes = `{ aggregate: "", cursor: {}, pipeline: [
 { $limit: 100 },
 { $project: { _id: 0, field: { $objectToArray: "$$ROOT" } } },
 { $unwind: { path: "$field", includeArrayIndex: "position" } },
 { $group: { _id: "$field.k", position: { $min: "$position" }, types: { $addToSet: { $type: "$field.v" } } } },
 { $sort: { position: 1, _id: 1 } },
] }`
	commandCollection = `{ listCollections: 1, filter: {} }`
	commandIndexes    = `{ listIndexes: "" }`
)

// samplers is the number of collections that are read at the same time.
const samplers = 8

// samplingTime limits reading all field names. Collections after it have none.
const samplingTime = 5 * time.Second

const (
	kindCollection = "c"
	kindView       = "v"
)

// Catalog lists the collections and views of the database with the names of their fields.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	collections, err := c.documents(ctx, c.database, prepare(commandCollections))
	if err != nil {
		return nil, err
	}
	list := []engine.Relation{}
	for _, item := range collections {
		name := item.Lookup("name").StringValue()
		// MongoDB keeps its own data in these.
		if strings.HasPrefix(name, "system.") {
			continue
		}
		o := engine.Relation{Schema: c.database, Name: name, Kind: kindCollection}
		if item.Lookup("type").StringValue() == "view" {
			o.Kind = kindView
		}
		list = append(list, o)
	}
	slices.SortFunc(list, func(a, b engine.Relation) int { return cmp.Compare(a.Name, b.Name) })
	if len(list) == 0 {
		// An empty database is one row without a name.
		return []engine.Relation{{Schema: c.database}}, nil
	}
	// Many slow views must not delay the list or make it fail.
	limited, cancel := context.WithTimeout(ctx, samplingTime)
	defer cancel()
	sampling, stop := withoutDeadline(limited)
	defer stop()
	var wait sync.WaitGroup
	free := make(chan struct{}, samplers)
	for i := range list {
		free <- struct{}{}
		wait.Go(func() {
			list[i].Columns = c.fieldNames(sampling, list[i].Name)
			<-free
		})
	}
	wait.Wait()
	return list, ctx.Err()
}

// fieldNames returns nothing for a collection that the user may not read or that takes too long.
func (c *Conn) fieldNames(ctx context.Context, collection string) []string {
	documents, _ := c.documents(ctx, c.database, prepareFor(collection, commandFieldNames))
	names := []string{}
	for _, d := range documents {
		values, _ := d.Lookup("names").Array().Values()
		for _, v := range values {
			if name := v.StringValue(); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// Details reads the fields of the first documents, the validation rules, the indexes and the commands that create them.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	// The page joins these lists and fails on null.
	d := engine.Details{Fields: []string{}, Names: []string{}, Columns: []string{}, Constraints: []string{}, Indexes: []string{}}
	command := prepare(commandCollection)
	command[1].Value = bson.D{{Key: "name", Value: obj.Name}}
	found, err := c.documents(ctx, c.database, command)
	if err != nil {
		return d, errors.New(describe(ctx, err)) //nolint:err113 // The text comes from MongoDB.
	}
	if len(found) == 0 {
		return d, errObjectMissing
	}
	fields, err := c.documents(ctx, c.database, prepareFor(obj.Name, commandFieldTypes))
	if err != nil {
		return d, errors.New(describe(ctx, err)) //nolint:err113 // The text comes from MongoDB.
	}
	for _, f := range fields {
		var v struct {
			Name  string `bson:"_id"`
			Types []string
		}
		if err = bson.Unmarshal(f, &v); err != nil {
			return d, err
		}
		slices.Sort(v.Types)
		d.Names = append(d.Names, v.Name)
		d.Fields = append(d.Fields, v.Name+": "+strings.Join(v.Types, " | "))
	}
	d.Columns = d.Fields

	var collection struct {
		Type    string
		Options bson.D
	}
	if err = bson.Unmarshal(found[0], &collection); err != nil {
		return d, err
	}
	create, err := text(append(bson.D{{Key: "create", Value: obj.Name}}, collection.Options...))
	if err != nil {
		return d, err
	}
	d.DDL = create
	if rules, ok := field(collection.Options, "validator"); ok {
		rule, e := text(rules)
		if e != nil {
			return d, e
		}
		d.Constraints = append(d.Constraints, rule)
	}
	if collection.Type == "view" {
		return d, nil
	}
	return d, c.indexes(ctx, obj.Name, &d)
}

func (c *Conn) indexes(ctx context.Context, collection string, d *engine.Details) error {
	list, err := c.documents(ctx, c.database, prepareFor(collection, commandIndexes))
	if err != nil {
		return errors.New(describe(ctx, err)) //nolint:err113 // The text comes from MongoDB.
	}
	create := bson.A{}
	for _, raw := range list {
		var index bson.D
		if err = bson.Unmarshal(raw, &index); err != nil {
			return err
		}
		index = slices.DeleteFunc(index, func(e bson.E) bool { return e.Key == "v" }) // The format version.
		line, e := bson.MarshalExtJSON(index, false, false)
		if e != nil {
			return e
		}
		d.Indexes = append(d.Indexes, string(line))
		// The server creates the index on _id with the collection.
		if name, _ := field(index, "name"); name != "_id_" {
			create = append(create, index)
		}
	}
	if len(create) > 0 {
		command, e := text(bson.D{{Key: "createIndexes", Value: collection}, {Key: "indexes", Value: create}})
		if e != nil {
			return e
		}
		d.DDL += "\n\n" + command
	}
	return nil
}
