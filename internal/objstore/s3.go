package objstore

import (
	"bytes"
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type Options struct {
	Endpoint, Region, Bucket, AccessKeyID, SecretAccessKey string
	UsePathStyle                                           bool
}
type Client struct {
	client *s3.Client
	bucket string
}

// New constructs a client from validated explicit configuration without loading
// shared AWS configuration, environment credentials, or metadata providers.
func New(o Options) *Client {
	cfg := aws.Config{Region: o.Region, Credentials: credentials.NewStaticCredentialsProvider(o.AccessKeyID, o.SecretAccessKey, ""), RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired}
	return &Client{bucket: o.Bucket, client: s3.NewFromConfig(cfg, func(opts *s3.Options) { opts.BaseEndpoint = aws.String(o.Endpoint); opts.UsePathStyle = o.UsePathStyle })}
}

func (c *Client) Put(ctx context.Context, key string, body []byte, contentType string) error {
	_, err := c.client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(c.bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentLength: aws.Int64(int64(len(body))), ContentType: aws.String(contentType)})
	if err != nil {
		return fmt.Errorf("put media object: %w", err)
	}
	return nil
}
func (c *Client) Delete(ctx context.Context, key string) error {
	_, err := c.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(c.bucket), Key: aws.String(key)})
	if err != nil {
		return fmt.Errorf("delete media object: %w", err)
	}
	return nil
}
