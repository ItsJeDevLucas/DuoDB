package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ItsJeDevLucas/duodb/db"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type mongoSource struct {
	client *mongo.Client
	db     *mongo.Database
	name   string
}

func openMongo(ctx context.Context, u *url.URL) (Source, error) {
	name := strings.TrimPrefix(u.Path, "/")
	if name == "" {
		return nil, fmt.Errorf("add the database name to the URL, e.g. mongodb://127.0.0.1:27017/mydb")
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := mongo.Connect(options.Client().ApplyURI(u.String()).SetServerSelectionTimeout(10 * time.Second))
	if err != nil {
		return nil, fmt.Errorf("cannot connect to MongoDB: %w", err)
	}
	if err := client.Ping(cctx, nil); err != nil {
		client.Disconnect(context.Background())
		return nil, fmt.Errorf("cannot connect to MongoDB: %w", err)
	}
	return &mongoSource{client: client, db: client.Database(name), name: name}, nil
}

func (s *mongoSource) Kind() string     { return "mongodb" }
func (s *mongoSource) Database() string { return s.name }
func (s *mongoSource) Close() error     { return s.client.Disconnect(context.Background()) }

func (s *mongoSource) Tables(ctx context.Context) ([]Table, error) {
	names, err := s.db.ListCollectionNames(ctx, bson.D{{Key: "type", Value: "collection"}})
	if err != nil {
		return nil, err
	}
	out := make([]Table, 0, len(names))
	for _, n := range names {
		if strings.HasPrefix(n, "system.") {
			continue
		}
		c, err := s.db.Collection(n).CountDocuments(ctx, bson.D{})
		if err != nil {
			return nil, err
		}
		out = append(out, Table{Name: n, Rows: c, Collection: CollectionName("", n)})
	}
	return out, nil
}

func (s *mongoSource) Read(ctx context.Context, table string, opts Options, fn func(string, db.Document) error) error {
	cur, err := s.db.Collection(table).Find(ctx, bson.D{})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var d bson.D
		if err := cur.Decode(&d); err != nil {
			return err
		}
		doc, _ := mongoValue(d, opts.ParseJSONText).(map[string]any)
		id := idText(doc["_id"])
		if err := fn(id, doc); err != nil {
			return err
		}
	}
	return cur.Err()
}

// mongoValue converts BSON into plain JSON-friendly values.
func mongoValue(v any, parseJSON bool) any {
	switch x := v.(type) {
	case nil:
		return nil
	case bson.D:
		m := make(map[string]any, len(x))
		for _, e := range x {
			m[e.Key] = mongoValue(e.Value, parseJSON)
		}
		return m
	case bson.M:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = mongoValue(e, parseJSON)
		}
		return m
	case bson.A:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = mongoValue(e, parseJSON)
		}
		return out
	case []any:
		return mongoValue(bson.A(x), parseJSON)
	case bson.ObjectID:
		return x.Hex()
	case bson.DateTime:
		return x.Time().UTC().Format(time.RFC3339Nano)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case bson.Decimal128:
		return json.Number(x.String())
	case int32:
		return json.Number(strconv.FormatInt(int64(x), 10))
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return json.Number(strconv.FormatFloat(x, 'g', -1, 64))
	case bool:
		return x
	case string:
		return maybeJSON(x, parseJSON)
	case bson.Binary:
		if x.Subtype == 4 && len(x.Data) == 16 { // UUID
			b := x.Data
			return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
		}
		return base64.StdEncoding.EncodeToString(x.Data)
	case bson.Timestamp:
		return json.Number(strconv.FormatUint(uint64(x.T), 10))
	case bson.Regex:
		return "/" + x.Pattern + "/" + x.Options
	case bson.Null, bson.Undefined:
		return nil
	}
	return fmt.Sprint(v)
}
