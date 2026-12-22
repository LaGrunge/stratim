// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package s3 keeps blobs in a bucket of S3, or of a service that speaks it.
package s3

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	aws_signer "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	aws_http "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
)

const (
	// How large the parts are that an object is written in; one
	// that fits is written at once.
	partSize = 8 << 20
	// How large they get for an object too large for maxParts.
	maxPartSize = 64 << 20
	// How many parts S3 takes.
	maxParts = 10_000
	// How many parts of an object are written at a time.
	parallelParts = 4
	// What all the parts being sent at a time take of the memory; the others
	// wait.
	maxPartsMemory = 96 << 20
	// The same for the objects written whole, which do not wait for parts.
	maxWholesMemory = 32 << 20
	// What the names of all objects start with, after the prefix: what else
	// is in the bucket is not touched.
	objectsRoot = "objects/"
	// How much S3 takes in one request, as by a link.
	maxSignedSize = 5 << 30

	// The connections kept to the service: enough for the
	// parallel writes.
	maxIdleConns = 64
	// How long the service may take to begin its answer.
	answerTimeout = 2 * time.Minute

	// The region of a service with an endpoint of its own,
	// which has none.
	customRegion = "us-east-1"
)

// Options are where the objects are kept. The credentials come from where
// every AWS tool looks for them: the environment, the shared files, the role
// of the machine or container.
type Options struct {
	Bucket string
	// Prefix is put before every key, with a slash, for a bucket that has
	// more than the blobs.
	Prefix string
	// Region is that of the bucket; "" for the one of the AWS configuration.
	Region string
	// Endpoint is the URL of a service other than AWS.
	Endpoint string
	// LinksEndpoint is the URL the links have instead of Endpoint, if others
	// reach the service there.
	LinksEndpoint string
	// NoLinks has SignGet and SignPut answer blob.ErrUnsupported, if others
	// do not reach the service at all.
	NoLinks bool
	// PathStyle has the bucket in the path, not in the host name.
	PathStyle bool
}

// Store is a blob.Store in a bucket.
type Store struct {
	client *s3.Client
	links  *s3.PresignClient // nil without links
	bucket string
	prefix string // what the names of the objects start with
	// parts and wholes bound the memory of what is being sent. What waits for
	// its source takes none of them: a source may be silent for long.
	parts, wholes *semaphore.Weighted
	// buffers are those of partSize, used again.
	buffers sync.Pool
}

// buffer is one of size bytes.
func (s *Store) buffer(size int64) []byte {
	if size == partSize {
		if buf, ok := s.buffers.Get().(*[partSize]byte); ok {
			return buf[:]
		}
	}
	return make([]byte, size)
}

// reuse has a buffer used again. It is not for one whose request failed:
// that may still be read.
func (s *Store) reuse(buf []byte) {
	if len(buf) == partSize {
		s.buffers.Put((*[partSize]byte)(buf))
	}
}

// errCredentials: there are none, or they could not be asked for. What the
// answer to that was is no answer of the service.
var errCredentials = errors.New("no AWS credentials")

// credentials tells its errors from those of the service.
type credentials struct{ aws.CredentialsProvider }

func (c credentials) Retrieve(ctx context.Context) (aws.Credentials, error) {
	creds, err := c.CredentialsProvider.Retrieve(ctx)
	if err != nil {
		return creds, fmt.Errorf("%w: %w", errCredentials, err)
	}
	return creds, nil
}

// checkEndpoint tells whether an endpoint is a URL, or not set.
func checkEndpoint(endpoint string) error {
	if endpoint == "" || strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
		return nil
	}
	return fmt.Errorf("the endpoint of the S3 blob store is %q, want http://<host> or https://<host>", endpoint)
}

// New makes the store. It asks nobody for anything, not for the credentials
// either, see blob.Probe.
func New(ctx context.Context, opts Options) (*Store, error) {
	if opts.Bucket == "" {
		return nil, errors.New("the bucket of the S3 blob store is not set")
	}
	prefix := strings.Trim(opts.Prefix, "/")
	if prefix != "" {
		if err := blob.CheckKey(prefix); err != nil {
			return nil, fmt.Errorf("the prefix of the S3 blob store: %w", err)
		}
		prefix += "/"
	}
	if err := cmp.Or(checkEndpoint(opts.Endpoint), checkEndpoint(opts.LinksEndpoint)); err != nil {
		return nil, err
	}
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithHTTPClient(aws_http.NewBuildableClient().WithTransportOptions(func(t *http.Transport) {
			t.MaxIdleConnsPerHost = maxIdleConns
			t.ResponseHeaderTimeout = answerTimeout
		})),
		// the checksums are in the headers, where every service reads them
		config.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		config.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired))
	if err != nil {
		return nil, err
	}
	if opts.Region != "" {
		cfg.Region = opts.Region
	}
	if opts.Endpoint != "" {
		cfg.BaseEndpoint = aws.String(opts.Endpoint)
		cfg.Region = cmp.Or(cfg.Region, customRegion)
	}
	if cfg.Region == "" {
		return nil, errors.New("the region of the S3 blob store is not set")
	}
	cfg.Credentials = credentials{cfg.Credentials}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = opts.PathStyle })
	s := &Store{
		client: client,
		bucket: opts.Bucket,
		prefix: prefix + objectsRoot,
		parts:  semaphore.NewWeighted(maxPartsMemory),
		wholes: semaphore.NewWeighted(maxWholesMemory),
	}
	if !opts.NoLinks {
		s.links = s3.NewPresignClient(s3.New(client.Options(), func(o *s3.Options) {
			if opts.LinksEndpoint != "" {
				o.BaseEndpoint = &opts.LinksEndpoint
			}
		}))
	}
	return s, nil
}

// object is the name of the object with the key in the bucket.
func (s *Store) object(key string) *string { return aws.String(s.prefix + key) }

// fail names what failed, and is one of the errors of blob if it is that.
func fail(ctx context.Context, what, key string, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s %s: %w: %w", what, key, ctxErr, err)
	}
	if kind := kindOf(err); kind != nil {
		return fmt.Errorf("%s %s: %w: %w", what, key, kind, err)
	}
	return fmt.Errorf("%s %s: %w", what, key, err)
}

// kindOf is which of the errors of blob an answer of the service is, or
// that there was none; nil if it is another.
func kindOf(err error) error {
	code := ""
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		code = apiErr.ErrorCode()
	}
	switch code {
	case "NoSuchBucket":
		return nil
	case "NoSuchUpload", "RequestTimeout", "BadDigest", "XAmzContentChecksumMismatch", "XAmzContentSHA256Mismatch":
		// the write was swept, or cut or damaged on its way
		return blob.ErrTemporary
	}
	var answer *aws_http.ResponseError
	if !errors.As(err, &answer) || answer.HTTPStatusCode() == 0 {
		if noAnswerForNow(err) {
			return blob.ErrTemporary
		}
		return nil
	}
	if errors.Is(err, errCredentials) {
		// no status of an object
		if answer.HTTPStatusCode() >= http.StatusInternalServerError {
			return blob.ErrTemporary
		}
		return nil
	}
	switch status := answer.HTTPStatusCode(); {
	case status == http.StatusNotFound:
		return blob.ErrNotFound
	case status == http.StatusPreconditionFailed:
		return blob.ErrExists
	case status == http.StatusRequestedRangeNotSatisfiable:
		return blob.ErrRange
	case status == http.StatusConflict, status == http.StatusTooManyRequests,
		status >= http.StatusInternalServerError && status != http.StatusNotImplemented:
		return blob.ErrTemporary
	}
	return nil
}

// noAnswerForNow tells whether a request that got no answer may get one
// later: the connection was not made or broke, or took too long. A name that
// is not known may be that of a service still starting. It is not so if the
// two do not understand each other, as with a certificate not trusted.
func noAnswerForNow(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	if op, ok := errors.AsType[*net.OpError](err); ok {
		// these two are alerts of TLS
		return op.Op != "remote error" && op.Op != "local error"
	}
	// a *url.Error is a net.Error whatever is in it, but tells its timeout
	network, ok := errors.AsType[net.Error](err)
	return ok && network.Timeout()
}

// ifNoneMatch is the condition of a write.
func ifNoneMatch(ifAbsent bool) *string {
	if ifAbsent {
		return aws.String("*")
	}
	return nil
}

// partSizeFor is how large the parts of an object are.
func partSizeFor(size int64) (int64, error) {
	if size <= partSize*maxParts {
		return partSize, nil
	}
	const step = 1 << 20
	part := (size/maxParts/step + 1) * step
	if part > maxPartSize {
		return 0, fmt.Errorf("%w: %d bytes are more than the S3 blob store takes", blob.ErrInvalid, size)
	}
	return part, nil
}

// Put implements blob.Store.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) (blob.Written, error) {
	if err := blob.CheckPut(key, size, opts); err != nil {
		return blob.Written{}, err
	}
	part, err := partSizeFor(size)
	if err != nil {
		return blob.Written{}, err
	}
	hold := part
	if size != blob.SizeUnknown {
		hold = min(part, size)
	}
	src := blob.NewSource(ctx, r, size, opts)
	buf := s.buffer(hold)
	n, done, err := src.Fill(buf)
	if err != nil {
		return blob.Written{}, fmt.Errorf("write %s: %w", key, err)
	}
	if done {
		return s.putWhole(ctx, key, buf[:n], src.Written(), opts.IfAbsent)
	}
	if opts.IfAbsent {
		// known before all of it is sent; the last request decides
		if _, err := s.Stat(ctx, key); err == nil {
			return blob.Written{}, fmt.Errorf("write %s: %w", key, blob.ErrExists)
		} else if !errors.Is(err, blob.ErrNotFound) {
			return blob.Written{}, err
		}
	}
	return s.putParts(ctx, key, src, buf, opts.IfAbsent)
}

// unsignedPayload leaves the SHA-256 of a body out of the signature, for a
// request with a checksum of the body in a signed header: made for the
// signature it would be read once more.
var unsignedPayload = s3.WithAPIOptions(aws_signer.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)

// putWhole writes an object in one request.
func (s *Store) putWhole(ctx context.Context, key string, content []byte, w blob.Written, ifAbsent bool) (blob.Written, error) {
	sum, err := base64SHA256(w.SHA256)
	if err != nil {
		return blob.Written{}, err
	}
	if err := s.wholes.Acquire(ctx, w.Size); err != nil {
		return blob.Written{}, err
	}
	defer s.wholes.Release(w.Size)
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: s.object(key), Body: bytes.NewReader(content), ContentLength: aws.Int64(w.Size),
		ChecksumSHA256: &sum, IfNoneMatch: ifNoneMatch(ifAbsent),
	}, unsignedPayload)
	if err != nil {
		return blob.Written{}, fail(ctx, "write", key, err)
	}
	return w, nil
}

// base64SHA256 is a sum in hex as S3 takes it.
func base64SHA256(sum string) (string, error) {
	b, err := hex.DecodeString(sum)
	return base64.StdEncoding.EncodeToString(b), err
}

// ProbeParts writes an object in parts, only if there is none: the condition
// is that of another request than for an object written whole, and a service
// may know but one of them. See blob.Probe.
func (s *Store) ProbeParts(ctx context.Context, key string, content []byte) error {
	src := blob.NewSource(ctx, bytes.NewReader(nil), 0, blob.PutOptions{})
	_, err := s.putParts(ctx, key, src, content, true)
	return err
}

// putParts writes an object in parts, none of which is seen until the last
// request makes them one: first, then the rest of src.
func (s *Store) putParts(ctx context.Context, key string, src *blob.Source, first []byte, ifAbsent bool) (_ blob.Written, err error) {
	upload, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: &s.bucket, Key: s.object(key), ChecksumAlgorithm: types.ChecksumAlgorithmCrc32,
	})
	if err != nil {
		return blob.Written{}, fail(ctx, "write", key, err)
	}
	defer func() {
		if err != nil {
			ctx, cancel := blob.Cleanup(ctx)
			defer cancel()
			// one that fails is left to Sweep
			_ = s.abort(ctx, s.object(key), upload.UploadId)
		}
	}()

	parts, err := s.sendParts(ctx, key, upload.UploadId, src, first)
	if err != nil {
		return blob.Written{}, err
	}
	_, err = s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &s.bucket, Key: s.object(key), UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts}, IfNoneMatch: ifNoneMatch(ifAbsent),
	})
	if err != nil {
		return blob.Written{}, fail(ctx, "write", key, err)
	}
	return src.Written(), nil
}

// sendParts sends first and the rest of src, some parts at a time.
func (s *Store) sendParts(ctx context.Context, key string, upload *string, src *blob.Source, first []byte) ([]types.CompletedPart, error) {
	size := int64(len(first))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(parallelParts)
	var parts []*types.CompletedPart
	var readErr error
	for buf, n, done := first, len(first), false; ; {
		// waits only while parts are being sent
		if readErr = s.parts.Acquire(groupCtx, size); readErr != nil {
			break
		}
		part := &types.CompletedPart{PartNumber: aws.Int32(int32(len(parts) + 1))} //nolint:gosec // maxParts at most
		parts = append(parts, part)
		sent, length := buf, n
		group.Go(func() error {
			defer s.parts.Release(size)
			if err := s.sendPart(groupCtx, key, upload, part, sent[:length]); err != nil {
				return err
			}
			s.reuse(sent)
			return nil
		})
		if done {
			break
		}
		buf = s.buffer(size)
		n, done, readErr = src.Fill(buf)
		if readErr == nil && n > 0 && len(parts) == maxParts {
			readErr = fmt.Errorf("%w: more than %d bytes of unknown size", blob.ErrInvalid, size*maxParts)
		}
		if readErr != nil || n == 0 {
			break
		}
	}
	if err := group.Wait(); err != nil {
		// that of the part that failed, not of those it stopped
		return nil, fail(ctx, "write", key, err)
	}
	if readErr != nil {
		return nil, fmt.Errorf("write %s: %w", key, readErr)
	}
	completed := make([]types.CompletedPart, len(parts))
	for i, part := range parts {
		completed[i] = *part
	}
	return completed, nil
}

// sendPart sends a part and fills in what the last request needs of it.
func (s *Store) sendPart(ctx context.Context, key string, upload *string, part *types.CompletedPart, content []byte) error {
	sum := base64.StdEncoding.EncodeToString(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(content)))
	sent, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: &s.bucket, Key: s.object(key), UploadId: upload, PartNumber: part.PartNumber,
		Body: bytes.NewReader(content), ContentLength: aws.Int64(int64(len(content))), ChecksumCRC32: &sum,
	},
		unsignedPayload)
	if err != nil {
		return err
	}
	part.ETag, part.ChecksumCRC32 = sent.ETag, &sum
	return nil
}

func (s *Store) abort(ctx context.Context, object, upload *string) error {
	_, err := s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &s.bucket, Key: object, UploadId: upload})
	return err
}

// Get implements blob.Store.
func (s *Store) Get(ctx context.Context, key string, rng blob.Range) (io.ReadCloser, blob.Info, error) {
	if err := blob.CheckGet(key, rng); err != nil {
		return nil, blob.Info{}, err
	}
	in := &s3.GetObjectInput{Bucket: &s.bucket, Key: s.object(key)}
	if rng.Offset > 0 || rng.Length > 0 {
		header := fmt.Sprintf("bytes=%d-", rng.Offset)
		if rng.Length > 0 && rng.Length <= math.MaxInt64-rng.Offset {
			header += strconv.FormatInt(rng.Offset+rng.Length-1, 10)
		}
		in.Range = &header
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		err = fail(ctx, "read", key, err)
		if in.Range == nil || rng.Offset > 0 || !errors.Is(err, blob.ErrRange) {
			return nil, blob.Info{}, err
		}
		// of an empty object every range is out: all of what there is now
		in.Range = nil
		if out, err = s.client.GetObject(ctx, in); err != nil {
			return nil, blob.Info{}, fail(ctx, "read", key, err)
		}
	}
	info := blob.Info{Key: key, Size: aws.ToInt64(out.ContentLength), ModTime: aws.ToTime(out.LastModified)}
	body := out.Body
	switch {
	case in.Range == nil || out.ContentRange == nil && rng.Offset == 0:
		// all of it, as a service may answer also if asked for its start
		if rng.Length > 0 {
			body = limited{io.LimitReader(body, rng.Length), body}
		}
	default:
		// bytes 0-9/100
		_, total, _ := strings.Cut(aws.ToString(out.ContentRange), "/")
		if info.Size, err = strconv.ParseInt(total, 10, 64); err != nil {
			out.Body.Close()
			return nil, blob.Info{}, fmt.Errorf("read %s: the service does not answer ranges: Content-Range %q",
				key, aws.ToString(out.ContentRange))
		}
	}
	return &reader{ctx: ctx, key: key, body: body}, info, nil
}

type limited struct {
	io.Reader
	io.Closer
}

// reader gives the errors of a body as those of blob.
type reader struct {
	ctx  context.Context //nolint:containedctx // of the one Get it is made for
	key  string
	body io.ReadCloser
}

func (r *reader) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if err == nil || errors.Is(err, io.EOF) {
		return n, err
	}
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	return n, fmt.Errorf("read %s: %w: %w", r.key, blob.ErrTemporary, err)
}

func (r *reader) Close() error { return r.body.Close() }

// Stat implements blob.Store.
func (s *Store) Stat(ctx context.Context, key string) (blob.Info, error) {
	if err := blob.CheckKey(key); err != nil {
		return blob.Info{}, err
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: s.object(key)})
	if err = fail(ctx, "stat", key, err); errors.Is(err, blob.ErrNotFound) {
		// the answer has no body to tell whether it is the bucket
		_, bucketErr := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket})
		if bucketErr = fail(ctx, "look for the bucket", s.bucket, bucketErr); errors.Is(bucketErr, blob.ErrNotFound) {
			return blob.Info{}, fmt.Errorf("stat %s: there is no bucket %s", key, s.bucket)
		} else if bucketErr != nil {
			return blob.Info{}, bucketErr
		}
	}
	if err != nil {
		return blob.Info{}, err
	}
	return blob.Info{Key: key, Size: aws.ToInt64(out.ContentLength), ModTime: aws.ToTime(out.LastModified)}, nil
}

// Delete implements blob.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := blob.CheckKey(key); err != nil {
		return err
	}
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: s.object(key)})
	if err = fail(ctx, "delete", key, err); errors.Is(err, blob.ErrNotFound) {
		return nil // as some services answer
	}
	return err
}

// List implements blob.Store.
func (s *Store) List(ctx context.Context, prefix, after string, limit int) (blob.Page, error) {
	if err := blob.CheckList(prefix, limit); err != nil {
		return blob.Page{}, err
	}
	in := &s3.ListObjectsV2Input{
		Bucket: &s.bucket, Prefix: s.object(prefix), MaxKeys: aws.Int32(int32(limit)), //nolint:gosec // checked
	}
	if after != "" {
		in.StartAfter = s.object(after)
	}
	out, err := s.client.ListObjectsV2(ctx, in)
	if err != nil {
		return blob.Page{}, fail(ctx, "list", prefix, err)
	}
	var page blob.Page
	for _, object := range out.Contents {
		key := strings.TrimPrefix(aws.ToString(object.Key), s.prefix)
		if aws.ToBool(out.IsTruncated) {
			page.Next = key
		}
		if blob.CheckKey(key) != nil {
			continue // not one of this store
		}
		page.Objects = append(page.Objects, blob.Info{
			Key: key, Size: aws.ToInt64(object.Size), ModTime: aws.ToTime(object.LastModified),
		})
	}
	return page, nil
}

// SignGet implements blob.Store.
func (s *Store) SignGet(ctx context.Context, key string, opts blob.SignGetOptions) (blob.SignedURL, error) {
	if err := blob.CheckSign(key, opts.Expires); err != nil {
		return blob.SignedURL{}, err
	}
	if s.links == nil {
		return blob.SignedURL{}, blob.ErrUnsupported
	}
	in := &s3.GetObjectInput{Bucket: &s.bucket, Key: s.object(key)}
	if opts.ContentType != "" {
		in.ResponseContentType = &opts.ContentType
	}
	if opts.ContentDisposition != "" {
		in.ResponseContentDisposition = &opts.ContentDisposition
	}
	expires, err := s.expiry(ctx, key, opts.Expires)
	if err != nil {
		return blob.SignedURL{}, err
	}
	signed, err := s.links.PresignGetObject(ctx, in, s3.WithPresignExpires(opts.Expires))
	if err != nil {
		return blob.SignedURL{}, fail(ctx, "sign", key, err)
	}
	return signedURL(signed, expires), nil
}

// SignPut implements blob.Store.
func (s *Store) SignPut(ctx context.Context, key string, opts blob.SignPutOptions) (blob.SignedURL, error) {
	if err := blob.CheckSignPut(key, opts); err != nil {
		return blob.SignedURL{}, err
	}
	if s.links == nil || opts.Size > maxSignedSize {
		return blob.SignedURL{}, fmt.Errorf("sign %s of %d bytes: %w", key, opts.Size, blob.ErrUnsupported)
	}
	sum, err := base64SHA256(opts.SHA256)
	if err != nil {
		return blob.SignedURL{}, err
	}
	expires, err := s.expiry(ctx, key, opts.Expires)
	if err != nil {
		return blob.SignedURL{}, err
	}
	signed, err := s.links.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: s.object(key), ContentLength: &opts.Size,
		ChecksumSHA256: &sum, IfNoneMatch: ifNoneMatch(opts.IfAbsent),
	}, s3.WithPresignExpires(opts.Expires))
	if err != nil {
		return blob.SignedURL{}, fail(ctx, "sign", key, err)
	}
	return signedURL(signed, expires), nil
}

// expiry is when a link signed now stops to work: with the credentials, if
// they do before.
func (s *Store) expiry(ctx context.Context, key string, after time.Duration) (time.Time, error) {
	expires := time.Now().Add(after)
	creds, err := s.client.Options().Credentials.Retrieve(ctx)
	if err != nil {
		return time.Time{}, fail(ctx, "sign", key, err)
	}
	if creds.CanExpire && creds.Expires.Before(expires) {
		return creds.Expires, nil
	}
	return expires, nil
}

func signedURL(signed *aws_signer.PresignedHTTPRequest, expires time.Time) blob.SignedURL {
	header := make(map[string]string, len(signed.SignedHeader))
	for name, values := range signed.SignedHeader {
		if !strings.EqualFold(name, "Host") { // the URL has it
			header[http.CanonicalHeaderKey(name)] = strings.Join(values, ",")
		}
	}
	return blob.SignedURL{Method: signed.Method, URL: signed.URL, Header: header, Expires: expires}
}

// Sweep implements blob.Store: the uploads in parts begun before then.
func (s *Store) Sweep(ctx context.Context, olderThan time.Duration) (int, error) {
	before := time.Now().Add(-olderThan)
	pages := s3.NewListMultipartUploadsPaginator(s.client, &s3.ListMultipartUploadsInput{Bucket: &s.bucket, Prefix: &s.prefix})
	n := 0
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return n, fail(ctx, "list the uploads of", s.bucket, err)
		}
		for _, upload := range page.Uploads {
			key := strings.TrimPrefix(aws.ToString(upload.Key), s.prefix)
			if aws.ToTime(upload.Initiated).After(before) || blob.CheckKey(key) != nil {
				continue // not old, or not one of this store
			}
			err := s.abort(ctx, upload.Key, upload.UploadId)
			if err = fail(ctx, "abort", aws.ToString(upload.Key), err); err != nil && !errors.Is(err, blob.ErrTemporary) {
				return n, err
			} else if err == nil {
				n++
			}
		}
	}
	return n, nil
}
