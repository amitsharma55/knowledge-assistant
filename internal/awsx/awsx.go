// Package awsx builds AWS SDK clients from the ambient credential chain.
//
// In EKS, Pod Identity exposes credentials through the container-credentials
// endpoint that config.LoadDefaultConfig reads automatically, so there is no
// credential handling here and no static keys anywhere.
package awsx

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// load reads the ambient AWS config. The region comes from the environment
// (AWS_REGION); every client fails fast if it is unset rather than on its
// first call.
func load(ctx context.Context) (aws.Config, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return aws.Config{}, fmt.Errorf("awsx: load aws config: %w", err)
	}
	if cfg.Region == "" {
		return aws.Config{}, fmt.Errorf("awsx: no AWS region; set AWS_REGION")
	}
	return cfg, nil
}

// BedrockRuntime returns a Bedrock Runtime client.
func BedrockRuntime(ctx context.Context) (*bedrockruntime.Client, error) {
	cfg, err := load(ctx)
	if err != nil {
		return nil, err
	}
	return bedrockruntime.NewFromConfig(cfg), nil
}

// S3 returns an S3 client.
func S3(ctx context.Context) (*s3.Client, error) {
	cfg, err := load(ctx)
	if err != nil {
		return nil, err
	}
	return s3.NewFromConfig(cfg), nil
}

// DynamoDB returns a DynamoDB client (token usage records).
func DynamoDB(ctx context.Context) (*dynamodb.Client, error) {
	cfg, err := load(ctx)
	if err != nil {
		return nil, err
	}
	return dynamodb.NewFromConfig(cfg), nil
}

// CloudWatch returns a CloudWatch client (token usage metrics).
func CloudWatch(ctx context.Context) (*cloudwatch.Client, error) {
	cfg, err := load(ctx)
	if err != nil {
		return nil, err
	}
	return cloudwatch.NewFromConfig(cfg), nil
}
