package kmssign

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/smithy-go/logging"
)

const (
	// MaxAttempts is the most attempts one KMS call makes, retries included. It equals the AWS SDK
	// for Go v2 standard retryer's default ("Max Number of Attempts 3",
	// https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-retries-timeouts.html,
	// accessed 2026-12-16) but is set explicitly, so neither AWS_MAX_ATTEMPTS nor a shared
	// config file can raise it, and a value of 0 ("retry ... until the request succeeds", same
	// page) is impossible. A throttled signature therefore fails the command with the
	// ThrottlingException instead of waiting without end; the pack is not written.
	MaxAttempts = 3

	// maxBackoff caps the delay between two attempts (the SDK default is 20 s).
	maxBackoff = 5 * time.Second
)

// NewClient returns a KMS client for keyRef whose credentials come only from the AWS SDK's
// default credential chain (environment, web identity token, shared configuration files, ECS
// task role, EC2 instance role; "Specifying Credentials",
// https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html, accessed
// 2026-12-16). EvidenceMesh never reads an AWS credential from a flag, a repository file or its
// own configuration, and never logs one.
//
// The region is the one in keyRef when keyRef is an ARN (arn:aws:kms:REGION:…); otherwise the
// region the default configuration names (AWS_REGION or the shared config file). With neither,
// NewClient fails rather than guess.
func NewClient(ctx context.Context, keyRef string) (*kms.Client, error) {
	if err := checkKeyRef(keyRef); err != nil {
		return nil, err
	}
	var opts []func(*config.LoadOptions) error
	if r := RegionFromARN(keyRef); r != "" {
		opts = append(opts, config.WithRegion(r))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("kms: AWS configuration: %w", err)
	}
	if cfg.Region == "" {
		return nil, errors.New("kms: no AWS region: give the key as an ARN, or set AWS_REGION (or a region in the AWS config file)")
	}
	return kms.NewFromConfig(cfg, func(o *kms.Options) { clientOptions(o, nil) }), nil
}

// clientOptions applies the settings every EvidenceMesh KMS client has: the bounded retryer
// (backoff nil means the SDK's exponential backoff with jitter, capped at maxBackoff) and no
// wire logging, so request and response bodies and signed headers are never written anywhere.
func clientOptions(o *kms.Options, backoff retry.BackoffDelayer) {
	o.Retryer = retry.NewStandard(func(so *retry.StandardOptions) {
		so.MaxAttempts = MaxAttempts
		so.MaxBackoff = maxBackoff
		if backoff != nil {
			so.Backoff = backoff
		}
	})
	// finalizeRetryMaxAttempts in the SDK would wrap the retryer again with a configured
	// attempt count; zero leaves ours in place.
	o.RetryMaxAttempts = 0
	o.RetryMode = aws.RetryModeStandard
	o.ClientLogMode = 0
	o.Logger = logging.Nop{}
}

// RegionFromARN returns the region field of an AWS ARN (arn:PARTITION:SERVICE:REGION:…), or ""
// when s is not an ARN (a key ID or an alias name).
func RegionFromARN(s string) string {
	parts := strings.SplitN(s, ":", 6)
	if len(parts) < 6 || parts[0] != "arn" || parts[2] != "kms" {
		return ""
	}
	return parts[3]
}
