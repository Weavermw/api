package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3 talks to any S3-compatible bucket: AWS S3, Cloudflare R2, Backblaze B2,
// Wasabi, MinIO-alikes and SeaweedFS all speak this protocol (doc 2). Because the
// document code only ever sees the Store interface, moving a company from local
// disk to a bucket is a configuration change, not a rewrite.
type S3 struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
	prefix  string
	maxTTL  time.Duration
}

// S3Config is everything a bucket needs. Region and Bucket are required; the rest
// have sensible defaults so a plain AWS setup is two environment variables.
type S3Config struct {
	Bucket string
	Region string
	// Endpoint overrides the AWS endpoint for an S3-compatible provider. It must
	// include the scheme, eg. https://s3.eu-central-1.wasabisys.com.
	Endpoint string
	// ForcePathStyle addresses the bucket as endpoint/bucket/key instead of
	// bucket.endpoint/key. Self-hosted endpoints almost always need this, because
	// they have no DNS wildcard for virtual-host style.
	ForcePathStyle bool
	// AccessKey and SecretKey are optional. When both are empty the driver falls
	// back to the ambient credential chain, which is what you want on EC2 or in a
	// container with an assumed role.
	AccessKey string
	SecretKey string
	// Prefix nests all keys under a folder inside the bucket, so several
	// environments can share one bucket without colliding.
	Prefix string
	// MaxPresignTTL caps how long a temporary download URL stays valid.
	MaxPresignTTL time.Duration
}

// NewS3 builds a client from cfg. Credentials are resolved lazily by the SDK, so a
// missing role fails on the first request with a clear error rather than at
// startup - except when static keys are configured, which are validated here.
func NewS3(ctx context.Context, cfg S3Config) (*S3, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("storage S3 bucket is not configured")
	}
	if cfg.Region == "" {
		// R2, Wasabi and most self-hosted buckets still want a region string for
		// signing, even when it is fictional. Refusing to guess avoids a signature
		// mismatch that is very hard to read.
		return nil, errors.New("storage S3 region is not configured")
	}

	loadOpts := []func(*config.LoadOptions) error{config.WithRegion(cfg.Region)}
	if cfg.AccessKey != "" || cfg.SecretKey != "" {
		if cfg.AccessKey == "" || cfg.SecretKey == "" {
			return nil, errors.New("storage S3 access key and secret key must be set together")
		}
		loadOpts = append(loadOpts,
			config.WithCredentialsProvider(
				credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, "")))
	}

	awsCfg, err := config.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("load AWS configuration: %w", err)
	}
	// Checksums are only computed when a caller explicitly asks for them. The
	// default also adds a trailing checksum to a streaming upload, which needs
	// either a seekable body or aws-chunked encoding that many S3-compatible
	// endpoints reject. Uploads here come straight off the HTTP body and are of
	// known length, so the simpler behaviour is the compatible one.
	awsCfg.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	awsCfg.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired

	endpoint := cfg.Endpoint
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		o.UsePathStyle = cfg.ForcePathStyle
	})

	maxTTL := cfg.MaxPresignTTL
	if maxTTL <= 0 {
		maxTTL = 15 * time.Minute
	}

	return &S3{
		client:  client,
		presign: s3.NewPresignClient(client),
		bucket:  cfg.Bucket,
		prefix:  strings.Trim(cfg.Prefix, "/"),
		maxTTL:  maxTTL,
	}, nil
}

func (s *S3) Driver() string { return "s3" }

// fullKey applies the configured bucket prefix. The returned key is what actually
// lands in the bucket, while the database only ever stores the unprefixed form, so
// changing STORAGE_S3_PREFIX later cannot orphan existing rows on a different
// prefix. That is a deployment concern, not something to solve per row.
func (s *S3) fullKey(key string) (string, error) {
	if err := ValidKey(key); err != nil {
		return "", err
	}
	if s.prefix == "" {
		return key, nil
	}
	return s.prefix + "/" + key, nil
}

func (s *S3) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	full, err := s.fullKey(key)
	if err != nil {
		return err
	}
	if size < 0 {
		// Without a length the SDK has to buffer the object or use an encoding the
		// endpoint may not understand. Every caller knows the size from the upload
		// headers, so an unknown length is a bug rather than a case to support.
		return fmt.Errorf("S3 upload for %q requires a known byte size", key)
	}

	length := size
	input := &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(full),
		Body:          body,
		ContentLength: &length,
	}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}

	if _, err := s.client.PutObject(ctx, input); err != nil {
		return fmt.Errorf("store object %q: %w", key, err)
	}
	return nil
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	full, err := s.fullKey(key)
	if err != nil {
		return nil, 0, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(full),
	})
	if err != nil {
		if isNoSuchKey(err) {
			return nil, 0, fmt.Errorf("%w: %q", ErrNotFound, key)
		}
		return nil, 0, fmt.Errorf("read stored object %q: %w", key, err)
	}
	// The caller closes the body, which is also how the SDK returns the connection
	// to the pool; downloads copy it to completion, so no draining is needed here.
	size := int64(0)
	if out.ContentLength != nil {
		size = *out.ContentLength
	}
	return out.Body, size, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	full, err := s.fullKey(key)
	if err != nil {
		return err
	}
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(full),
	}); err != nil {
		if isNoSuchKey(err) {
			return nil
		}
		return fmt.Errorf("delete stored object %q: %w", key, err)
	}
	return nil
}

func (s *S3) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	full, err := s.fullKey(key)
	if err != nil {
		return "", err
	}
	if ttl <= 0 || ttl > s.maxTTL {
		ttl = s.maxTTL
	}
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(full),
	}, func(o *s3.PresignOptions) { o.Expires = ttl })
	if err != nil {
		return "", fmt.Errorf("presign download for %q: %w", key, err)
	}
	return req.URL, nil
}

// isNoSuchKey recognises a missing object across providers. AWS answers with a
// typed NoSuchKey, some compatible buckets return a plain 404, and a few put the
// word "NoSuchKey" in an unclassified error body, so all three are checked.
func isNoSuchKey(err error) bool {
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return true
	}
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "NoSuchKey") || strings.Contains(strings.ToLower(msg), "no such key")
}
