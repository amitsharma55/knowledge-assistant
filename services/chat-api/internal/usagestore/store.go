// Package usagestore persists per-query token usage: one DynamoDB item for the
// Admin Usage tab and cost reports, and one CloudWatch PutMetricData for the
// per-team alarms. It is only built when KA_USAGE_TABLE is set (AWS deploys).
package usagestore

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/example/knowledge-assistant/internal/usage"
)

// Namespace holds the app's own token metrics; the chat-api role may only
// PutMetricData into it.
const Namespace = "KA/Tokens"

type dynamoAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type cloudwatchAPI interface {
	PutMetricData(ctx context.Context, in *cloudwatch.PutMetricDataInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error)
}

// Store writes and reads usage records.
type Store struct {
	DB            dynamoAPI
	CW            cloudwatchAPI
	Table         string
	RetentionDays int // 0 -> items never expire
	Log           *slog.Logger
}

// Item is one answered query. pk groups a team's month so a month report is a
// single Query; sk sorts by time, so a date range is a BETWEEN on it.
type Item struct {
	PK           string       `json:"pk"`
	SK           string       `json:"sk"`
	QueryID      string       `json:"queryId"`
	Team         string       `json:"team"`
	Question     string       `json:"question"`
	Time         time.Time    `json:"ts"`
	InputTokens  int          `json:"inputTokens"`
	OutputTokens int          `json:"outputTokens"`
	CostUSD      float64      `json:"costUSD"`
	NearLimit    bool         `json:"nearLimit"`
	DurationMs   int64        `json:"durationMs"` // question received to answer done; calls overlap, so not their sum
	Calls        []usage.Call `json:"calls"`
	ExpiresAt    int64        `json:"expiresAt,omitempty"` // DynamoDB TTL, epoch seconds
}

// One set of tags for the table, the API response and usage.Call.
func jsonTags(o *attributevalue.EncoderOptions)       { o.TagKey = "json" }
func jsonTagsDecode(o *attributevalue.DecoderOptions) { o.TagKey = "json" }

// skTime is fixed-width so sort keys order lexically by time. RFC3339Nano
// trims trailing zeros, which would sort "05.1Z" before "05Z".
const skTime = "2006-01-02T15:04:05.000000000Z"

func pk(team string, t time.Time) string { return "TEAM#" + team + "#" + t.UTC().Format("2006-01") }

// writeTimeout bounds a detached write; a slow AWS call must not pile up
// goroutines behind it.
const writeTimeout = 5 * time.Second

// Record writes t's DynamoDB item and CloudWatch metrics. It detaches from
// ctx's cancellation -- it runs as the SSE stream closes, exactly when the
// request context is cancelled -- and logs failures instead of returning
// them: a lost usage record must never fail or delay an answer. Callers run
// it with `go`.
func (s *Store) Record(ctx context.Context, t *usage.Tally) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()

	in, out, cost := t.Totals()
	item := Item{
		PK: pk(t.Team, t.Time), SK: t.Time.UTC().Format(skTime) + "#" + t.QueryID,
		QueryID: t.QueryID, Team: t.Team, Question: t.Question, Time: t.Time.UTC(),
		InputTokens: in, OutputTokens: out, CostUSD: cost, NearLimit: t.NearLimit(),
		// Record runs as the answer stream closes, so now is when it finished.
		DurationMs: time.Since(t.Time).Milliseconds(),
		Calls:      t.Calls(),
	}
	if s.RetentionDays > 0 {
		item.ExpiresAt = t.Time.AddDate(0, 0, s.RetentionDays).Unix()
	}
	if err := s.put(ctx, item); err != nil {
		s.logger().Warn("usagestore: put item failed", "err", err, "queryId", t.QueryID)
	}
	if err := s.metrics(ctx, item); err != nil {
		s.logger().Warn("usagestore: put metrics failed", "err", err, "queryId", t.QueryID)
	}
}

func (s *Store) put(ctx context.Context, item Item) error {
	av, err := attributevalue.MarshalMapWithOptions(item, jsonTags)
	if err != nil {
		return fmt.Errorf("usagestore: encode item: %w", err)
	}
	_, err = s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.Table), Item: av})
	return err
}

// metrics publishes per-team totals. Team is the only dimension because the
// alarms are per team; per-model detail is in DynamoDB, and Bedrock's own
// AWS/Bedrock metrics already split by model. NearContextLimit has no
// dimension: one account-wide alarm watches it, and an alarm only matches a
// metric's exact dimensions. The DynamoDB item records which team it was.
func (s *Store) metrics(ctx context.Context, item Item) error {
	team := []cwtypes.Dimension{{Name: aws.String("Team"), Value: aws.String(item.Team)}}
	near := 0.0
	if item.NearLimit {
		near = 1
	}
	datum := func(name string, v float64, unit cwtypes.StandardUnit, dims []cwtypes.Dimension) cwtypes.MetricDatum {
		return cwtypes.MetricDatum{MetricName: aws.String(name), Dimensions: dims, Timestamp: aws.Time(item.Time), Value: aws.Float64(v), Unit: unit}
	}
	_, err := s.CW.PutMetricData(ctx, &cloudwatch.PutMetricDataInput{
		Namespace: aws.String(Namespace),
		MetricData: []cwtypes.MetricDatum{
			datum("InputTokens", float64(item.InputTokens), cwtypes.StandardUnitCount, team),
			datum("OutputTokens", float64(item.OutputTokens), cwtypes.StandardUnitCount, team),
			datum("CostUSD", item.CostUSD, cwtypes.StandardUnitNone, team),
			datum("NearContextLimit", near, cwtypes.StandardUnitNone, nil),
		},
	})
	return err
}

// Query returns team's items with from <= time <= to, oldest first. It reads
// one partition per calendar month in the range.
func (s *Store) Query(ctx context.Context, team string, from, to time.Time) ([]Item, error) {
	from, to = from.UTC(), to.UTC()
	if from.After(to) {
		return nil, fmt.Errorf("usagestore: from %s is after to %s", from.Format(time.RFC3339), to.Format(time.RFC3339))
	}
	lo := from.Format(skTime)
	// "~" sorts after "#", so the bound covers every query id at exactly `to`.
	hi := to.Format(skTime) + "~"
	var items []Item
	for m := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC); !m.After(to); m = m.AddDate(0, 1, 0) {
		in := &dynamodb.QueryInput{
			TableName:              aws.String(s.Table),
			KeyConditionExpression: aws.String("pk = :pk AND sk BETWEEN :from AND :to"),
			ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
				":pk":   &ddbtypes.AttributeValueMemberS{Value: pk(team, m)},
				":from": &ddbtypes.AttributeValueMemberS{Value: lo},
				":to":   &ddbtypes.AttributeValueMemberS{Value: hi},
			},
		}
		for {
			out, err := s.DB.Query(ctx, in)
			if err != nil {
				return nil, fmt.Errorf("usagestore: query %s: %w", pk(team, m), err)
			}
			for _, av := range out.Items {
				var it Item
				if err := attributevalue.UnmarshalMapWithOptions(av, &it, jsonTagsDecode); err != nil {
					return nil, fmt.Errorf("usagestore: decode item: %w", err)
				}
				items = append(items, it)
			}
			if out.LastEvaluatedKey == nil {
				break
			}
			in.ExclusiveStartKey = out.LastEvaluatedKey
		}
	}
	return items, nil
}

// limitsPK holds the limits admins set in the Usage tab, one item per team.
// It cannot collide with usage partitions, which all start "TEAM#". These
// override usage_team_limits for the tab only: the CloudWatch alarms keep the
// Terraform thresholds.
const limitsPK = "LIMITS"

type limitItem struct {
	PK string `json:"pk"`
	SK string `json:"sk"` // team slug
	usage.Limit
}

// SetLimit saves team's limit, replacing any earlier one.
func (s *Store) SetLimit(ctx context.Context, team string, l usage.Limit) error {
	av, err := attributevalue.MarshalMapWithOptions(limitItem{PK: limitsPK, SK: team, Limit: l}, jsonTags)
	if err != nil {
		return fmt.Errorf("usagestore: encode limit: %w", err)
	}
	if _, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.Table), Item: av}); err != nil {
		return fmt.Errorf("usagestore: put limit for %s: %w", team, err)
	}
	return nil
}

// Limits returns every limit set in the Usage tab, by team.
func (s *Store) Limits(ctx context.Context) (usage.Limits, error) {
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.Table),
		KeyConditionExpression:    aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{":pk": &ddbtypes.AttributeValueMemberS{Value: limitsPK}},
	}
	out := usage.Limits{}
	for {
		page, err := s.DB.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("usagestore: query limits: %w", err)
		}
		for _, av := range page.Items {
			var it limitItem
			if err := attributevalue.UnmarshalMapWithOptions(av, &it, jsonTagsDecode); err != nil {
				return nil, fmt.Errorf("usagestore: decode limit: %w", err)
			}
			out[it.SK] = it.Limit
		}
		if page.LastEvaluatedKey == nil {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

func (s *Store) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}
