package usagestore

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/example/knowledge-assistant/internal/usage"
)

type stubDynamo struct {
	put            *dynamodb.PutItemInput
	putErrAtCall   error // ctx.Err() at the moment PutItem ran
	putHasDeadline bool
	putErr         error
	queries        []*dynamodb.QueryInput
	// pages[pk] is returned page by page for that partition.
	pages map[string][][]Item
}

func (s *stubDynamo) PutItem(ctx context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	s.put = in
	s.putErrAtCall = ctx.Err()
	_, s.putHasDeadline = ctx.Deadline()
	return &dynamodb.PutItemOutput{}, s.putErr
}

func (s *stubDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	s.queries = append(s.queries, in)
	pk := in.ExpressionAttributeValues[":pk"].(*ddbtypes.AttributeValueMemberS).Value
	page := 0
	if in.ExclusiveStartKey != nil {
		page = 1
	}
	pages := s.pages[pk]
	out := &dynamodb.QueryOutput{}
	if page >= len(pages) {
		return out, nil
	}
	for _, it := range pages[page] {
		av, err := attributevalue.MarshalMapWithOptions(it, jsonTags)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, av)
	}
	if page+1 < len(pages) {
		out.LastEvaluatedKey = map[string]ddbtypes.AttributeValue{"pk": &ddbtypes.AttributeValueMemberS{Value: pk}}
	}
	return out, nil
}

type stubCloudWatch struct {
	in  *cloudwatch.PutMetricDataInput
	err error
}

func (s *stubCloudWatch) PutMetricData(_ context.Context, in *cloudwatch.PutMetricDataInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error) {
	s.in = in
	return &cloudwatch.PutMetricDataOutput{}, s.err
}

var queryTime = time.Date(2026, 12, 4, 15, 4, 5, 0, time.UTC)

func tally() *usage.Tally {
	ctx, t := usage.Start(context.Background(), "star", "q-1", "what is the LA deadline?")
	t.Time = queryTime
	usage.Add(ctx, usage.Call{Caller: "rerank", Model: "gpt", EstimatedInput: 800, InputTokens: 900, OutputTokens: 40, CostUSD: 0.001})
	usage.Add(ctx, usage.Call{Caller: "answer", Model: "claude", EstimatedInput: 3000, InputTokens: 3100, OutputTokens: 400, CostUSD: 0.02})
	usage.MarkNearLimit(ctx)
	return t
}

func TestRecordWritesOneItemPerQuery(t *testing.T) {
	db, cw := &stubDynamo{}, &stubCloudWatch{}
	s := &Store{DB: db, CW: cw, Table: "ka-token-usage", RetentionDays: 400}

	s.Record(context.Background(), tally())

	if aws.ToString(db.put.TableName) != "ka-token-usage" {
		t.Fatalf("table = %q", aws.ToString(db.put.TableName))
	}
	var got Item
	if err := attributevalue.UnmarshalMapWithOptions(db.put.Item, &got, jsonTagsDecode); err != nil {
		t.Fatal(err)
	}
	if got.PK != "TEAM#star#2026-12" {
		t.Fatalf("pk = %q, want TEAM#star#2026-12", got.PK)
	}
	if !strings.HasPrefix(got.SK, "2026-12-04T15:04:05.000000000Z#") || !strings.HasSuffix(got.SK, "#q-1") {
		t.Fatalf("sk = %q, want <fixed-width UTC time>#q-1", got.SK)
	}
	if got.InputTokens != 4000 || got.OutputTokens != 440 || !got.NearLimit || len(got.Calls) != 2 {
		t.Fatalf("item = %+v", got)
	}
	if got.CostUSD < 0.0209 || got.CostUSD > 0.0211 {
		t.Fatalf("cost = %v, want 0.021", got.CostUSD)
	}
	if got.Calls[1].Caller != "answer" || got.Calls[1].EstimatedInput != 3000 {
		t.Fatalf("calls[1] = %+v", got.Calls[1])
	}
	if want := queryTime.AddDate(0, 0, 400).Unix(); got.ExpiresAt != want {
		t.Fatalf("expiresAt = %d, want %d", got.ExpiresAt, want)
	}
}

func TestRecordPublishesPerTeamMetrics(t *testing.T) {
	cw := &stubCloudWatch{}
	s := &Store{DB: &stubDynamo{}, CW: cw, Table: "t"}

	s.Record(context.Background(), tally())

	if aws.ToString(cw.in.Namespace) != "KA/Tokens" {
		t.Fatalf("namespace = %q", aws.ToString(cw.in.Namespace))
	}
	want := map[string]float64{"InputTokens": 4000, "OutputTokens": 440, "NearContextLimit": 1}
	for _, d := range cw.in.MetricData {
		if aws.ToString(d.MetricName) == "NearContextLimit" {
			// One account-wide alarm watches this; an alarm matches a metric's
			// exact dimensions, so a Team dimension would hide teams that have
			// no per-team alarm. The DynamoDB item says which team it was.
			if len(d.Dimensions) != 0 {
				t.Fatalf("NearContextLimit dimensions = %+v, want none", d.Dimensions)
			}
		} else if len(d.Dimensions) != 1 || aws.ToString(d.Dimensions[0].Name) != "Team" || aws.ToString(d.Dimensions[0].Value) != "star" {
			t.Fatalf("%s dimensions = %+v, want only Team=star (the alarms are per team)", aws.ToString(d.MetricName), d.Dimensions)
		}
		if !d.Timestamp.Equal(queryTime) {
			t.Fatalf("%s timestamp = %v, want the query time", aws.ToString(d.MetricName), d.Timestamp)
		}
		name := aws.ToString(d.MetricName)
		if name == "CostUSD" {
			if v := aws.ToFloat64(d.Value); v < 0.0209 || v > 0.0211 {
				t.Fatalf("CostUSD = %v", v)
			}
			continue
		}
		if v, ok := want[name]; !ok || aws.ToFloat64(d.Value) != v {
			t.Fatalf("metric %s = %v, want %v (known: %v)", name, aws.ToFloat64(d.Value), v, ok)
		}
		if name != "NearContextLimit" && d.Unit != cwtypes.StandardUnitCount {
			t.Fatalf("%s unit = %q, want Count", name, d.Unit)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatalf("metrics not published: %v", want)
	}
}

func TestRecordSurvivesRequestCancellation(t *testing.T) {
	// Record runs as the SSE stream closes, which is exactly when the request
	// context is cancelled. Writing with that context would lose every record.
	db := &stubDynamo{}
	s := &Store{DB: db, CW: &stubCloudWatch{}, Table: "t"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	s.Record(ctx, tally())

	if db.put == nil {
		t.Fatal("no item written")
	}
	if err := db.putErrAtCall; err != nil {
		t.Fatalf("write used a cancelled context: %v", err)
	}
	if !db.putHasDeadline {
		t.Fatal("the detached write must still have a timeout")
	}
}

func TestRecordFailuresAreLoggedNotFatal(t *testing.T) {
	var buf strings.Builder
	cw := &stubCloudWatch{err: errors.New("cw down")}
	s := &Store{
		DB: &stubDynamo{putErr: errors.New("ddb down")}, CW: cw, Table: "t",
		Log: slog.New(slog.NewTextHandler(&buf, nil)),
	}

	s.Record(context.Background(), tally())

	if cw.in == nil {
		t.Fatal("a DynamoDB failure must not skip the metrics")
	}
	if !strings.Contains(buf.String(), "ddb down") || !strings.Contains(buf.String(), "cw down") {
		t.Fatalf("both failures should be logged:\n%s", buf.String())
	}
}

func TestQuerySpansMonthsAndPages(t *testing.T) {
	db := &stubDynamo{pages: map[string][][]Item{
		"TEAM#star#2026-11": {{{QueryID: "nov-1"}}, {{QueryID: "nov-2"}}},
		"TEAM#star#2026-12": {{{QueryID: "dec-1"}}},
	}}
	s := &Store{DB: db, Table: "t"}
	from := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 2, 23, 59, 59, 0, time.UTC)

	items, err := s.Query(context.Background(), "star", from, to)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range items {
		ids = append(ids, it.QueryID)
	}
	if strings.Join(ids, ",") != "nov-1,nov-2,dec-1" {
		t.Fatalf("ids = %v, want both months, all pages, in order", ids)
	}
	if len(db.queries) != 3 {
		t.Fatalf("queries = %d, want 3 (two pages of November, one of December)", len(db.queries))
	}
	q := db.queries[0]
	lo := q.ExpressionAttributeValues[":from"].(*ddbtypes.AttributeValueMemberS).Value
	hi := q.ExpressionAttributeValues[":to"].(*ddbtypes.AttributeValueMemberS).Value
	if lo != "2026-11-28T00:00:00.000000000Z" || !strings.HasPrefix(hi, "2026-12-02T23:59:59.000000000Z") || hi <= "2026-12-02T23:59:59.000000000Z#" {
		t.Fatalf("sk range = %q..%q, want it to cover every query id at the end time", lo, hi)
	}
}

func TestQueryRejectsInvertedRange(t *testing.T) {
	s := &Store{DB: &stubDynamo{}, Table: "t"}
	if _, err := s.Query(context.Background(), "star", queryTime, queryTime.Add(-time.Hour)); err == nil {
		t.Fatal("from after to should be an error")
	}
}

func TestSetLimitThenLimitsRoundTrips(t *testing.T) {
	db := &stubDynamo{}
	s := &Store{DB: db, Table: "t"}
	if err := s.SetLimit(context.Background(), "star", usage.Limit{DailyTokens: 5000, MonthlyCostUSD: 12.5}); err != nil {
		t.Fatal(err)
	}
	if pk := db.put.Item["pk"].(*ddbtypes.AttributeValueMemberS).Value; pk != limitsPK {
		t.Fatalf("pk = %q, want %q: a TEAM# key would mix limits into usage months", pk, limitsPK)
	}
	// Feed the written item back through Query, as DynamoDB would.
	got, err := (&Store{DB: limitsDynamo{db.put.Item}, Table: "t"}).Limits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (usage.Limit{DailyTokens: 5000, MonthlyCostUSD: 12.5}); got["star"] != want || len(got) != 1 {
		t.Fatalf("limits = %+v, want star %+v", got, want)
	}
}

type limitsDynamo struct {
	item map[string]ddbtypes.AttributeValue
}

func (limitsDynamo) PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	return &dynamodb.PutItemOutput{}, nil
}

func (l limitsDynamo) Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return &dynamodb.QueryOutput{Items: []map[string]ddbtypes.AttributeValue{l.item}}, nil
}
