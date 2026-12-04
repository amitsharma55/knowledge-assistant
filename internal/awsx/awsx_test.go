package awsx

import (
	"context"
	"testing"
)

func TestBedrockRuntimeUsesRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "us-east-1")
	// No credentials needed: the client is built lazily and signs only on a call.
	c, err := BedrockRuntime(context.Background())
	if err != nil {
		t.Fatalf("BedrockRuntime: %v", err)
	}
	if c == nil {
		t.Fatal("BedrockRuntime returned a nil client")
	}
}

func TestS3UsesRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "us-east-1")
	c, err := S3(context.Background())
	if err != nil {
		t.Fatalf("S3: %v", err)
	}
	if c == nil {
		t.Fatal("S3 returned a nil client")
	}
}

func TestDynamoDBAndCloudWatchUseRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "us-east-1")
	if c, err := DynamoDB(context.Background()); err != nil || c == nil {
		t.Fatalf("DynamoDB: %v, %v", c, err)
	}
	if c, err := CloudWatch(context.Background()); err != nil || c == nil {
		t.Fatalf("CloudWatch: %v, %v", c, err)
	}
}

func TestClientsFailFastWithoutRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent")
	if _, err := DynamoDB(context.Background()); err == nil {
		t.Fatal("DynamoDB without a region should fail")
	}
	if _, err := CloudWatch(context.Background()); err == nil {
		t.Fatal("CloudWatch without a region should fail")
	}
}
