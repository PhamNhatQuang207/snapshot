# Milestone 4: Photo Uploads and Thumbnail Lambda Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. `CLAUDE.md` rules take precedence: inside this approved plan, work without pausing after every step, but **ASK** before every push, `terraform apply`, `make up`/`make down`, and any other AWS change.

**Goal:** Add optional photo uploads to Snapshot posts via presigned S3 PUT URLs, asynchronous thumbnail generation via a Go AWS Lambda (`provided.al2023`, `arm64`) and a local Moto/SQS Docker worker sharing the same resize package, CloudFront `/media/*` serving via OAC, and React composer/stage support.

**Architecture:** `post-service` issues 5-minute presigned S3 PUT URLs (`POST /api/posts/upload-url`) locked to `image/jpeg`, `image/png`, or `image/webp` up to `5 MiB`, and validates both ownership (`sub`) and S3 object existence (`HeadObject`) on `POST /api/posts`. Uploading into `media/uploads/<user_id>/<photo_id>.<ext>` triggers `lambdas/thumbnail` (`cmd/lambda` on AWS via direct S3 notification, `cmd/local` locally via Moto S3 → SQS), which resizes the image in pure Go to a ≤ 600 px JPEG at `media/thumbs/<user_id>/<photo_id>.jpg`. `proto/` carries `media_key` over gRPC to `feed-service`, and the React UI displays `thumb_url` with a one-shot fallback to `image_url`.

**Tech Stack:** Go 1.27 (`aws-sdk-go-v2/service/s3`, `aws-lambda-go`, `golang.org/x/image/webp`, `golang.org/x/image/draw`), Protocol Buffers (`buf`), pgx/v5, React 19 + Vite + Vitest, Moto (`motoserver/moto:5.2.6`), Terraform AWS provider (`~> 6.59`), GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-12-04-milestone-4-photo-uploads-design.md` (read it alongside this plan; § numbers below refer to it).

## Global Constraints

**Working rules**
- Work on local branch `milestone-4`, created from `origin/main` (`8232383`). Push only with `git push origin HEAD:main`, and only after the owner says yes.
- Tick each step (`- [x]`) in this file once verified, and include the ticks in that task's commit.
- Before every commit: inspect `git status`, stage only the task's files plus this plan (never `.playwright-mcp/`, `lambdas/thumbnail/dist/thumbnail.zip`, Terraform plans, or state files), and use the repo-local identity (`PhamNhatQuang207 <156569397+PhamNhatQuang207@users.noreply.github.com>`).
- TDD: write the failing test first, watch it fail, implement the minimal change, watch it pass.
- **Every task adds to learning note 17** (`docs/learn/17-s3-presigned-uploads-and-lambda.md`) under these exact headings: `## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`. Commit the note with the task.

**Fixed values**
- Allowed upload formats:
  - `image/jpeg` → `.jpg`
  - `image/png` → `.png`
  - `image/webp` → `.webp`
- Upload limits: size `1` to `5,242,880` bytes (`5 MiB`); presigned PUT URL lifetime `5 minutes`.
- S3 key layout:
  - Upload key: `media/uploads/<user_id>/<photo_id>.<ext>` (where `<user_id>` is a UUID `sub` and `<photo_id>` is a generated UUID)
  - Thumbnail key: `media/thumbs/<user_id>/<photo_id>.jpg`
- Public URL mapping (derived deterministically from `media_key`):
  - `image_url`: `"/media/uploads/<user_id>/<photo_id>.<ext>"`
  - `thumb_url`: `"/media/thumbs/<user_id>/<photo_id>.jpg"`
  - Both JSON fields use `omitempty` and are omitted when `media_key == ""`.
- Thumbnail output & guards: JPEG `Quality: 85`, longest edge max `600 px` (aspect ratio preserved; no upscaling if already ≤ 600 px), `image.DecodeConfig` max dimensions `8000 × 8000`, `Content-Type: image/jpeg`, `Cache-Control: public, max-age=31536000, immutable`.
- `post-service` environment variables:
  - `MEDIA_BUCKET` (required; locally `snapshot-media`, on AWS `${aws_s3_bucket.media.id}`)
  - `MEDIA_PUBLIC_ENDPOINT` (optional; locally `http://localhost:5000` so browsers reach Moto outside Docker while `HeadObject` uses `AWS_ENDPOINT_URL=http://moto:5000`; unset on AWS)
- Local Moto resources (`local/aws-setup.sh`):
  - S3 bucket `snapshot-media` with CORS allowing `PUT`, `GET`, `HEAD` from `http://localhost:5173`
  - SQS DLQ `snapshot-thumbnails-dlq` + queue `snapshot-thumbnails` (`maxReceiveCount: 5`)
  - S3 notification: `s3:ObjectCreated:*` filtered by prefix `media/uploads/` → `snapshot-thumbnails`
  - Vite dev proxy: `/media` → `http://localhost:5000` rewritten to `/snapshot-media/media...`
- AWS resources (`infra/env/media.tf`):
  - S3 bucket `snapshot-media-<account_id>` (`force_destroy = true`), private with OAC, CORS allowing `PUT`/`GET`/`HEAD` from `https://<cloudfront_domain>`, lifecycle aborting incomplete multipart uploads after 1 day
  - SQS DLQ `snapshot-thumbnail-dlq` (14-day retention)
  - CloudWatch log group `/aws/lambda/snapshot-thumbnail` (`retention_in_days = 7`)
  - IAM role `snapshot-thumbnail-lambda` (least-privilege `s3:GetObject` on `media/uploads/*`, `s3:PutObject` on `media/thumbs/*`, `sqs:SendMessage` on `snapshot-thumbnail-dlq`, CloudWatch Logs on its log group)
  - Lambda `snapshot-thumbnail` (`provided.al2023`, `arm64`, 256 MB, 30s timeout, zip at `lambdas/thumbnail/dist/thumbnail.zip` — gitignored, `maximum_retry_attempts = 2`, `on_failure` → `snapshot-thumbnail-dlq`)

## Review Focus

1. **Cross-user `media_key` theft or dangling posts:** `POST /api/posts` must reject any `media_key` that does not match `^media/uploads/<caller.Subject>/<uuid>\.(jpg|png|webp)$` or fails S3 `HeadObject`, returning `400` rather than saving a stolen or non-existent photo.
2. **Infinite S3 → Lambda trigger loop:** S3 notifications filter strictly on `media/uploads/`, `internal/thumb` skips any key outside `media/uploads/`, and Lambda IAM only allows `s3:PutObject` on `media/thumbs/*`.
3. **Oversized or decompression-bomb images:** `POST /api/posts/upload-url` caps `size_bytes` at `5,242,880` and signs `ContentLength` into the presigned PUT; `internal/thumb` reads at most `5 MiB + 1` bytes and checks `image.DecodeConfig` (`<= 8000 × 8000`) before decoding pixels.
4. **Freshly uploaded photo before thumbnail exists:** React renders `thumb_url` first and swaps once to `image_url` on `<img>` `onError`; CloudFront sets `error_caching_min_ttl = 0` on `403`/`404` (without changing status codes) so `/media/thumbs/...jpg` is never stuck on a 10-second negative cache.
5. **Teardown safety without touching bootstrap state:** `verify-clean.sh` flags `snapshot-web-*` and `snapshot-media-*` S3 buckets, `snapshot*` Lambda functions, and `/aws/lambda/snapshot*` log groups, while never flagging `snapshot-tfstate-*` or `snapshot-github-actions`.

## File Map

| Path | Responsibility |
|---|---|
| `local/aws-setup.sh`, `local/moto-check/moto_test.go` | Moto S3 media bucket, CORS, `s3:ObjectCreated:*` → SQS notification, and SDK proof test |
| `proto/snapshot/post/v1/post.proto`, `gen/go/` | `Post.media_key = 5` protobuf field and regenerated Go stubs |
| `services/post-service/internal/posts/` | `media_key` column, `MediaStore` interface + S3 implementation, `POST /api/posts/upload-url`, `HeadObject` check on `POST /api/posts`, `image_url`/`thumb_url` JSON fields, gRPC `MediaKey` |
| `services/feed-service/internal/feed/` | Read `MediaKey` from gRPC `Post` and derive `image_url`/`thumb_url` for `GET /api/feed` |
| `lambdas/thumbnail/` | Standalone Go module: `internal/thumb` resizer, `cmd/lambda` S3 event handler, `cmd/local` Moto SQS worker, `Dockerfile` |
| `scripts/build-thumbnail-lambda.sh`, `.github/workflows/thumbnail-lambda.yml` | Builds `lambdas/thumbnail/dist/thumbnail.zip` (`linux/arm64`) and CI check workflow |
| `frontend/src/{api,App}.*`, `frontend/vite.config.ts` | Photo picker/preview/upload flow, thumbnail rendering + `image_url` fallback, `/media` local Vite proxy |
| `docker-compose.yml`, `scripts/fixtures/`, `scripts/seed.sh` | Local `MEDIA_BUCKET` env, `thumbnail-worker` container, committed sample JPEG fixtures, photo seed + thumb verification |
| `infra/env/{media,edge,identity,addons,outputs,variables}.tf`, `scripts/{up,verify-clean,verify-clean_test}.sh`, `.github/workflows/terraform.yml` | AWS S3 media bucket, Lambda + DLQ, CloudFront `/media/*` OAC + `error_caching_min_ttl = 0`, Pod Identity S3 access, `up.sh` build/probe, teardown checks |
| `docs/learn/17-s3-presigned-uploads-and-lambda.md`, `CLAUDE.md`, `README.md` | Learning note 17 + Milestone 4 wrap-up docs |

---

### Task 1: Local Moto S3 + S3→SQS proof test, `local/aws-setup.sh`, and note 17 scaffold

**Files:**
- Modify: `local/moto-check/go.mod`, `local/moto-check/moto_test.go`, `local/aws-setup.sh`
- Create: `docs/learn/17-s3-presigned-uploads-and-lambda.md`

**Interfaces:**
- Produces: Moto bucket `snapshot-media` (with CORS for `http://localhost:5173`), SQS queue `snapshot-thumbnails` + DLQ `snapshot-thumbnails-dlq`, and S3 prefix notification `media/uploads/` → `snapshot-thumbnails`, proven by `TestS3PresignedPutAndSQSNotification` in `local/moto-check/moto_test.go`.

- [x] **Step 1: Scaffold learning note 17**

Create `docs/learn/17-s3-presigned-uploads-and-lambda.md` with the five standard headings and initial notes for presigned S3 uploads and S3 → Lambda:

```markdown
# 17. S3 Presigned Uploads and Thumbnail Lambda

## What it is

- **Object storage (Amazon S3):** stores binary files (photos, videos, build artifacts) as objects keyed by path inside a bucket, separate from relational databases.
- **Presigned URL:** a temporary, cryptographically signed HTTPS URL generated by a backend that holds IAM permissions. The browser uses it to `PUT` a file directly to S3 with locked `Content-Type`, `Content-Length`, and expiration, without needing AWS credentials or sending file bytes through the API server.
- **Event-driven serverless compute (S3 → AWS Lambda):** S3 emits an `ObjectCreated` event whenever a file lands under a watched prefix (`media/uploads/`), triggering a stateless Lambda function to resize the image asynchronously and write the thumbnail to a separate prefix (`media/thumbs/`).
- **CloudFront Origin Access Control (OAC):** keeps the S3 media bucket completely private while allowing CloudFront to fetch and cache `/media/*` objects over HTTPS.

## Why big tech uses it

- File uploads stay off application pods and load balancers, so one slow mobile upload never ties up API worker threads or triggers ALB body-size limits.
- Thumbnailing scales independently from zero to burst concurrency without keeping idle image-processing servers running.
- Separating `media/uploads/` and `media/thumbs/` prevents infinite S3 → Lambda recursion and lets CDN edge nodes cache immutable resized assets for a year.

## How it's wired here

- **Local (`Moto`):** `local/aws-setup.sh` creates the `snapshot-media` bucket with CORS for `http://localhost:5173`, creates SQS queue `snapshot-thumbnails` (plus `snapshot-thumbnails-dlq`), and wires S3 `s3:ObjectCreated:*` notifications filtered on `media/uploads/` into that queue. `local/moto-check/moto_test.go` verifies Moto supports presigned `PUT`, `HeadObject`, and prefix-filtered S3 → SQS notifications.

## Interview talking points

- Why presigned URLs instead of uploading `multipart/form-data` through `post-service`: keeps large binary payloads out of EKS pods and ALB memory/timeouts while still enforcing auth, MIME type, and max byte size at URL-issue time.

## How to tear down

- Local: `docker compose down` stops Moto (in-memory S3/SQS state is discarded).
```

- [x] **Step 2: Write the failing Moto S3 + S3→SQS proof test**

In `local/moto-check/`, add `github.com/aws/aws-sdk-go-v2/service/s3` to `local/moto-check/go.mod` (`go get github.com/aws/aws-sdk-go-v2/service/s3`), and append `TestS3PresignedPutAndSQSNotification` to `local/moto-check/moto_test.go`:

```go
// Add imports to local/moto-check/moto_test.go:
//   "bytes"
//   "encoding/json"
//   "io"
//   "net/http"
//   "strings"
//   "github.com/aws/aws-sdk-go-v2/service/s3"
//   s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

func TestS3PresignedPutAndSQSNotification(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	presigner := s3.NewPresignClient(s3c)
	sqsc := sqs.NewFromConfig(cfg)

	bucket := uniqueName("moto-media")
	must[*s3.CreateBucketOutput](t)(s3c.CreateBucket(ctx, &s3.CreateBucketInput{
		Bucket: aws.String(bucket),
		CreateBucketConfiguration: &s3types.CreateBucketConfiguration{
			LocationConstraint: s3types.BucketLocationConstraintApSoutheast1,
		},
	}))
	t.Cleanup(func() {
		listed, err := s3c.ListObjectsV2(context.Background(), &s3.ListObjectsV2Input{Bucket: aws.String(bucket)})
		if err == nil {
			for _, obj := range listed.Contents {
				_, _ = s3c.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: obj.Key})
			}
		}
		_, _ = s3c.DeleteBucket(context.Background(), &s3.DeleteBucketInput{Bucket: aws.String(bucket)})
	})

	qURL, qARN := createQueue(t, sqsc, "moto-thumb", nil)
	_, err := s3c.PutBucketNotificationConfiguration(ctx, &s3.PutBucketNotificationConfigurationInput{
		Bucket: aws.String(bucket),
		NotificationConfiguration: &s3types.NotificationConfiguration{
			QueueConfigurations: []s3types.QueueConfiguration{{
				QueueArn: aws.String(qARN),
				Events:   []s3types.Event{s3types.EventS3ObjectCreatedAll},
				Filter: &s3types.NotificationConfigurationFilter{
					Key: &s3types.S3KeyFilter{
						FilterRules: []s3types.FilterRule{{
							Name:  s3types.FilterRuleNamePrefix,
							Value: aws.String("media/uploads/"),
						}},
					},
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("put bucket notification: %v", err)
	}

	// Non-upload key (media/thumbs/...) must NOT notify the queue (loop guard).
	payload := []byte("fake-jpeg-bytes")
	_, err = s3c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String("media/thumbs/u1/p1.jpg"),
		Body:   bytes.NewReader(payload),
	})
	if err != nil {
		t.Fatalf("put thumb object: %v", err)
	}

	// Upload via presigned PUT URL with locked ContentType and ContentLength.
	uploadKey := "media/uploads/u1/p1.jpg"
	signed, err := presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(bucket),
		Key:           aws.String(uploadKey),
		ContentType:   aws.String("image/jpeg"),
		ContentLength: aws.Int64(int64(len(payload))),
	}, s3.WithPresignExpires(5*time.Minute))
	if err != nil {
		t.Fatalf("presign put: %v", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, signed.URL, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "image/jpeg")
	req.ContentLength = int64(len(payload))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP PUT presigned URL: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("presigned PUT status = %d, want 2xx", resp.StatusCode)
	}

	head, err := s3c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(uploadKey)})
	if err != nil {
		t.Fatalf("HeadObject after presigned PUT: %v", err)
	}
	if aws.ToString(head.ContentType) != "image/jpeg" {
		t.Fatalf("HeadObject ContentType = %q, want image/jpeg", aws.ToString(head.ContentType))
	}

	var keys []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msgOut := must[*sqs.ReceiveMessageOutput](t)(sqsc.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:        aws.String(qURL),
			WaitTimeSeconds: 1,
		}))
		for _, m := range msgOut.Messages {
			var body struct {
				Event   string `json:"Event"`
				Records []struct {
					S3 struct {
						Object struct {
							Key string `json:"key"`
						} `json:"object"`
					} `json:"s3"`
				} `json:"Records"`
			}
			_ = json.Unmarshal([]byte(aws.ToString(m.Body)), &body)
			for _, rec := range body.Records {
				keys = append(keys, rec.S3.Object.Key)
			}
		}
		if slices.Contains(keys, uploadKey) {
			break
		}
	}
	if !slices.Contains(keys, uploadKey) {
		t.Fatalf("expected %q in S3->SQS notification keys, got %v", uploadKey, keys)
	}
	for _, k := range keys {
		if strings.HasPrefix(k, "media/thumbs/") {
			t.Fatalf("unexpected notification for thumb prefix key %q", k)
		}
	}
}
```

- [x] **Step 3: Run `moto-check` against Moto to verify the S3 + SQS test passes**

```bash
docker compose up -d --wait moto
(cd local/moto-check && go get github.com/aws/aws-sdk-go-v2/service/s3 && go mod tidy && MOTO_ENDPOINT=http://localhost:5000 go test -count=1 -v -run TestS3PresignedPutAndSQSNotification ./...)
```
Expected: `PASS` (`TestS3PresignedPutAndSQSNotification`), confirming Moto supports presigned PUT, `HeadObject`, and `media/uploads/` prefix filtering for S3 → SQS notifications.

- [x] **Step 4: Update `local/aws-setup.sh` to create `snapshot-media`, CORS, `snapshot-thumbnails`, and S3 notification**

Append to `local/aws-setup.sh` (right before `echo "local AWS ready"`):

```bash
if ! aws s3api head-bucket --bucket snapshot-media >/dev/null 2>&1; then
  aws s3api create-bucket --bucket snapshot-media \
    --create-bucket-configuration LocationConstraint=ap-southeast-1 >/dev/null
fi
aws s3api put-bucket-cors --bucket snapshot-media --cors-configuration '{
  "CORSRules": [{
    "AllowedOrigins": ["http://localhost:5173"],
    "AllowedMethods": ["GET", "HEAD", "PUT"],
    "AllowedHeaders": ["*"],
    "ExposeHeaders": ["ETag"],
    "MaxAgeSeconds": 3600
  }]
}'

thumb_arn="$(consumer_queue snapshot-thumbnails)"
aws s3api put-bucket-notification-configuration --bucket snapshot-media --notification-configuration "{
  \"QueueConfigurations\": [{
    \"QueueArn\": \"$thumb_arn\",
    \"Events\": [\"s3:ObjectCreated:*\"],
    \"Filter\": {\"Key\": {\"FilterRules\": [{\"Name\": \"prefix\", \"Value\": \"media/uploads/\"}]}}
  }]
}"
```

- [x] **Step 5: Verify `local/aws-setup.sh` runs cleanly in Compose twice (idempotent)**

```bash
docker compose up -d --wait moto
docker compose run --rm aws-setup
docker compose run --rm aws-setup
docker compose down
```
Expected: both runs print `local AWS ready` and exit 0, then `docker compose down` stops Moto cleanly.

- [x] **Step 6: Commit Task 1**

```bash
git add local/moto-check/go.mod local/moto-check/go.sum local/moto-check/moto_test.go local/aws-setup.sh docs/learn/17-s3-presigned-uploads-and-lambda.md docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(local): Moto media bucket, S3->SQS trigger and proof test"
```

---

### Task 2: Protobuf contract (`post.proto`) and generated Go stubs

**Files:**
- Modify: `proto/snapshot/post/v1/post.proto`
- Regenerate: `gen/go/snapshot/post/v1/post.pb.go` (and `gen/go/go.mod` / `gen/go/go.sum` if needed)

**Interfaces:**
- Produces: `postv1.Post.MediaKey` (`string` field #5, getter `GetMediaKey() string`).

- [x] **Step 1: Add `media_key = 5` to `proto/snapshot/post/v1/post.proto`**

```protobuf
message Post {
  string id = 1;
  string author_id = 2;
  string caption = 3;
  google.protobuf.Timestamp created_at = 4;
  string media_key = 5;
}
```

- [x] **Step 2: Run `make proto` and verify `buf breaking`, vet, and build**

```bash
make proto
buf breaking --against '.git#branch=origin/main'
(cd gen/go && go vet ./... && go build ./...)
```
Expected: `buf lint` and `buf breaking` exit 0, `gen/go/snapshot/post/v1/post.pb.go` contains `MediaKey string`, and `go vet`/`go build` pass.

- [x] **Step 3: Commit Task 2**

```bash
git add proto/snapshot/post/v1/post.proto gen/go/ docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(proto): add media_key field to Post message"
```

---

### Task 3: `post-service` — `media_key` column, S3 `MediaStore`, upload-url endpoint, validated `POST /api/posts`, and gRPC

**Files:**
- Modify: `services/post-service/go.mod`, `services/post-service/go.sum`
- Modify: `services/post-service/internal/posts/schema.sql`
- Modify: `services/post-service/internal/posts/post.go`
- Create: `services/post-service/internal/posts/media.go`, `services/post-service/internal/posts/media_test.go`
- Modify: `services/post-service/internal/posts/postgres.go`, `services/post-service/internal/posts/postgres_test.go`
- Modify: `services/post-service/internal/posts/fake_store_test.go`
- Modify: `services/post-service/internal/posts/handler.go`, `services/post-service/internal/posts/handler_test.go`
- Modify: `services/post-service/internal/posts/grpc.go`, `services/post-service/internal/posts/grpc_test.go`
- Modify: `services/post-service/cmd/server/main.go`
- Modify: `docs/learn/17-s3-presigned-uploads-and-lambda.md`

**Interfaces:**
- Consumes: `postv1.Post.MediaKey` from Task 2.
- Produces:
  - `posts.Post` fields: `MediaKey string \`json:"-"\``, `ImageURL string \`json:"image_url,omitempty"\``, `ThumbURL string \`json:"thumb_url,omitempty"\``
  - `posts.MediaStore` interface:
    ```go
    type MediaStore interface {
        PresignUpload(ctx context.Context, key, contentType string, sizeBytes int64) (string, error)
        Exists(ctx context.Context, key string) (bool, error)
    }
    ```
  - `posts.Store.Create(ctx context.Context, authorID, caption, mediaKey string) (Post, error)`
  - `posts.NewHandler(store Store, media MediaStore, verifier *auth.Verifier, logger *slog.Logger) http.Handler`
  - `posts.MediaURLs(mediaKey string) (imageURL, thumbURL string)` and `posts.ValidateMediaKey(authorID, mediaKey string) error`
  - `posts.NewS3MediaStore(bucket, publicEndpoint string, baseCfg aws.Config) *S3MediaStore`

- [x] **Step 1: Write failing unit & handler tests**

Add `services/post-service/internal/posts/media_test.go` testing `ExtensionForContentType`, `ValidateUploadRequest`, `ValidateMediaKey` (accepts `media/uploads/<callerSub>/<uuid>.jpg|png|webp`; rejects another user's sub, `media/thumbs/...`, traversal `..`, bad ext, empty photo ID), and `MediaURLs`:

```go
package posts

import (
	"errors"
	"testing"
)

func TestValidateUploadRequest(t *testing.T) {
	ext, err := ValidateUploadRequest("image/jpeg", 1024)
	if err != nil || ext != ".jpg" {
		t.Fatalf("jpeg got (%q, %v), want (.jpg, nil)", ext, err)
	}
	if ext, err := ValidateUploadRequest("image/png", MaxUploadBytes); err != nil || ext != ".png" {
		t.Fatalf("png at max got (%q, %v), want (.png, nil)", ext, err)
	}
	if ext, err := ValidateUploadRequest("image/webp", 1); err != nil || ext != ".webp" {
		t.Fatalf("webp min got (%q, %v), want (.webp, nil)", ext, err)
	}
	for _, tc := range []struct {
		name string
		ct   string
		sz   int64
	}{
		{"gif disallowed", "image/gif", 100},
		{"svg disallowed", "image/svg+xml", 100},
		{"zero size", "image/jpeg", 0},
		{"negative size", "image/jpeg", -5},
		{"too large", "image/jpeg", MaxUploadBytes + 1},
	} {
		if _, err := ValidateUploadRequest(tc.ct, tc.sz); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

func TestValidateMediaKey(t *testing.T) {
	owner := "11111111-1111-4111-8111-111111111111"
	other := "22222222-2222-4222-8222-222222222222"
	photo := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	valid := "media/uploads/" + owner + "/" + photo + ".jpg"
	if err := ValidateMediaKey(owner, valid); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	for _, bad := range []string{
		"media/uploads/" + other + "/" + photo + ".jpg",
		"media/thumbs/" + owner + "/" + photo + ".jpg",
		"media/uploads/" + owner + "/../" + photo + ".jpg",
		"media/uploads/" + owner + "/not-a-uuid.jpg",
		"media/uploads/" + owner + "/" + photo + ".gif",
	} {
		if err := ValidateMediaKey(owner, bad); !errors.Is(err, errInvalidMediaKey) {
			t.Errorf("key %q: got %v, want errInvalidMediaKey", bad, err)
		}
	}
}

func TestMediaURLs(t *testing.T) {
	if img, thumb := MediaURLs(""); img != "" || thumb != "" {
		t.Fatalf("empty got (%q, %q), want empty", img, thumb)
	}
	img, thumb := MediaURLs("media/uploads/u1/p1.webp")
	if img != "/media/uploads/u1/p1.webp" || thumb != "/media/thumbs/u1/p1.jpg" {
		t.Fatalf("got (%q, %q)", img, thumb)
	}
}
```

Also update `services/post-service/internal/posts/handler_test.go`, `grpc_test.go`, and `postgres_test.go` to add tests for:
- `POST /api/posts/upload-url`: unauthenticated → `401`; bad `content_type` or `size_bytes` → `400`; valid → `200` returning `upload_url` and `media_key` matching `media/uploads/<aliceID>/<uuid>.png` (and presigner called with `"image/png"`, `2048`).
- `POST /api/posts` with `media_key`:
  - cross-user `media_key` → `400` without calling `HeadObject` or `Create`
  - missing S3 object (`Exists` returns `false, nil`) → `400` (`"uploaded media not found"`)
  - valid existing object → `201` with `image_url` and `thumb_url` populated (and `GET /api/posts` returns them too).
- `grpc_test.go`: `GetPosts` returns `MediaKey` on `postv1.Post`.
- `postgres_test.go`: `Create` with `media_key` persists it and `ListRecent`/`GetByIDs` return `ImageURL`/`ThumbURL`.

- [x] **Step 2: Run tests to verify they fail**

```bash
cd services/post-service && go test ./...
```
Expected: FAIL (compile errors for missing `ValidateUploadRequest`, `ValidateMediaKey`, `MediaStore`, updated `Create`/`NewHandler`).

- [x] **Step 3: Implement `schema.sql`, `post.go`, `media.go`, `postgres.go`, `handler.go`, `grpc.go`, `cmd/server/main.go`, and update `fake_store_test.go`**

1. Add `github.com/aws/aws-sdk-go-v2/service/s3` to `services/post-service/go.mod`:
   ```bash
   cd services/post-service && go get github.com/aws/aws-sdk-go-v2/service/s3 && go mod tidy
   ```
2. Update `services/post-service/internal/posts/schema.sql`:
   ```sql
   CREATE TABLE IF NOT EXISTS posts.posts (
     id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
     author_id  text NOT NULL DEFAULT '',
     caption    text NOT NULL CHECK (char_length(caption) BETWEEN 1 AND 2200),
     media_key  text NOT NULL DEFAULT '',
     created_at timestamptz NOT NULL DEFAULT now()
   );
   ALTER TABLE posts.posts ADD COLUMN IF NOT EXISTS author_id text NOT NULL DEFAULT '';
   ALTER TABLE posts.posts ADD COLUMN IF NOT EXISTS media_key text NOT NULL DEFAULT '';
   ```
3. Update `services/post-service/internal/posts/post.go`:
   - Add `MediaKey string \`json:"-"\``, `ImageURL string \`json:"image_url,omitempty"\``, `ThumbURL string \`json:"thumb_url,omitempty"\`` to `Post`.
   - Helper `WithMedia(p Post) Post` sets `p.ImageURL, p.ThumbURL = MediaURLs(p.MediaKey)` and returns `p`.
   - Update `Store.Create(ctx context.Context, authorID, caption, mediaKey string) (Post, error)`.
4. Create `services/post-service/internal/posts/media.go`:
   - `const MaxUploadBytes int64 = 5 << 20` (`5,242,880`), `const presignTTL = 5 * time.Minute`.
   - `MediaStore` interface (`PresignUpload`, `Exists`).
   - `ValidateUploadRequest(contentType string, sizeBytes int64) (string, error)` mapping `"image/jpeg"` → `".jpg"`, `"image/png"` → `".png"`, `"image/webp"` → `".webp"`.
   - `ValidateMediaKey(authorID, mediaKey string) error`: splits prefix `"media/uploads/"`, ensures `<userID>/<filename>` matches `userID == authorID`, parses UUID stem (`uuid.Parse(stem)`), checks extension is `.jpg`, `.png`, or `.webp`.
   - `MediaURLs(mediaKey string) (imageURL, thumbURL string)`: checks `strings.HasPrefix(mediaKey, "media/uploads/")`, strips extension and builds `"/media/thumbs/" + stem + ".jpg"`.
   - `S3MediaStore`:
     - Uses `s3Client` (`s3.NewFromConfig(baseCfg)`) for `HeadObject` (`Exists` inspects `smithy.APIError` / `types.NotFound` / HTTP 404 → `false, nil`; other errors → `false, err`).
     - Uses `presignClient`: if `publicEndpoint != ""` (local Moto), constructs a dedicated `s3.NewFromConfig(baseCfg, func(o *s3.Options) { o.BaseEndpoint = aws.String(publicEndpoint); o.UsePathStyle = true })` before wrapping with `s3.NewPresignClient(...)`.
     - `PresignUpload` calls `PresignPutObject` with `Bucket`, `Key`, `ContentType`, `ContentLength`, and `s3.WithPresignExpires(presignTTL)`.
5. Update `services/post-service/internal/posts/postgres.go`:
   - `Create(ctx, authorID, caption, mediaKey)`: inserts `(author_id, caption, media_key)`, scans `media_key`, returns `WithMedia(p)`. (Note: `post.created` outbox payload remains `NewPostCreated(uuid.NewString(), p)`.)
   - `ListRecent` and `GetByIDs`: select `media_key` and apply `WithMedia(p)`.
6. Update `services/post-service/internal/posts/handler.go`:
   - Add `media MediaStore` field to `handler`, update `NewHandler(store Store, media MediaStore, verifier *auth.Verifier, logger *slog.Logger)`.
   - Register `mux.Handle("POST /api/posts/upload-url", verifier.Require(http.HandlerFunc(h.uploadURL)))`.
   - `uploadURL`: decodes `{ content_type, size_bytes }`, calls `ValidateUploadRequest`, gets `caller, _ := auth.FromContext(r.Context())`, builds `mediaKey := fmt.Sprintf("media/uploads/%s/%s%s", caller.Subject, uuid.NewString(), ext)`, calls `h.media.PresignUpload(r.Context(), mediaKey, req.ContentType, req.SizeBytes)`, responds `200 {"upload_url": url, "media_key": mediaKey}`.
   - `create`: decodes `{ caption, media_key }`; trims `req.MediaKey`; if non-empty, calls `ValidateMediaKey(caller.Subject, mediaKey)` (`400` on error) and `h.media.Exists(r.Context(), mediaKey)` (`500` on error, `400 {"error":"uploaded media not found"}` if `!ok`). Calls `h.store.Create(r.Context(), caller.Subject, caption, mediaKey)`.
7. Update `services/post-service/internal/posts/grpc.go`:
   - Populate `MediaKey: p.MediaKey` on `&postv1.Post{...}`.
8. Update `services/post-service/cmd/server/main.go`:
   - Require `MEDIA_BUCKET` env var (`os.Getenv("MEDIA_BUCKET")`), read optional `MEDIA_PUBLIC_ENDPOINT`, instantiate `media := posts.NewS3MediaStore(mediaBucket, os.Getenv("MEDIA_PUBLIC_ENDPOINT"), awsCfg)`, pass to `posts.NewHandler(store, media, auth.NewVerifier(authCfg), logger)`.

- [x] **Step 4: Run unit tests, Postgres integration tests, and `go vet`**

```bash
(cd services/post-service && go vet ./... && go test -race ./...)
docker compose up -d --wait postgres
POSTS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot_test?sslmode=disable' go test -C services/post-service -count=1 -v ./internal/posts/
docker compose down
```
Expected: all unit, race, and Postgres tests PASS.

- [x] **Step 5: Update note 17 (`docs/learn/17-s3-presigned-uploads-and-lambda.md`) & commit Task 3**

Add a bullet to `## How it's wired here` covering `post-service` (`MEDIA_BUCKET`, `MEDIA_PUBLIC_ENDPOINT`, `POST /api/posts/upload-url`, `ValidateMediaKey`, `HeadObject`, `image_url`/`thumb_url`).

```bash
git add services/post-service/ docs/learn/17-s3-presigned-uploads-and-lambda.md docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(post-service): presigned S3 upload URLs and media_key validation"
```

---

### Task 4: `feed-service` — hydrate `media_key` into `image_url` and `thumb_url`

**Files:**
- Modify: `services/feed-service/internal/feed/feed.go`
- Modify: `services/feed-service/internal/feed/grpc_clients.go`
- Modify: `services/feed-service/internal/feed/grpc_clients_test.go`
- Modify: `services/feed-service/internal/feed/handler_test.go`

**Interfaces:**
- Consumes: `postv1.Post.GetMediaKey()` from Task 2.
- Produces: `feed.Post` with `ImageURL string \`json:"image_url,omitempty"\`` and `ThumbURL string \`json:"thumb_url,omitempty"\``; `feed.MediaURLs(mediaKey string) (imageURL, thumbURL string)`.

- [x] **Step 1: Write failing tests in `grpc_clients_test.go` and `handler_test.go`**

In `services/feed-service/internal/feed/grpc_clients_test.go`, add `TestGRPCPostClient_GetPostsMapsMediaKey`:
- Stub `PostService` returns two posts: one with `MediaKey: "media/uploads/u1/p1.png"` and one with `MediaKey: ""`.
- Assert the hydrated `feed.Post` slice has `ImageURL: "/media/uploads/u1/p1.png"` & `ThumbURL: "/media/thumbs/u1/p1.jpg"` on the first, and `""` / `""` on the second.

In `services/feed-service/internal/feed/handler_test.go`, verify `GET /api/feed` serializes `image_url` and `thumb_url` when present and omits them when empty.

- [x] **Step 2: Run tests to verify they fail**

```bash
cd services/feed-service && go test ./...
```
Expected: FAIL (`ImageURL`/`ThumbURL` missing on `feed.Post`).

- [x] **Step 3: Implement `MediaURLs` in `feed.go` and mapping in `grpc_clients.go`**

In `services/feed-service/internal/feed/feed.go`:
- Add `ImageURL string \`json:"image_url,omitempty"\`` and `ThumbURL string \`json:"thumb_url,omitempty"\`` to `Post`.
- Add `MediaURLs(mediaKey string) (imageURL, thumbURL string)`:
  ```go
  // MediaURLs converts an S3 upload key ("media/uploads/<u>/<id>.<ext>") into CloudFront paths.
  func MediaURLs(mediaKey string) (imageURL, thumbURL string) {
  	const prefix = "media/uploads/"
  	if !strings.HasPrefix(mediaKey, prefix) {
  		return "", ""
  	}
  	rest := strings.TrimPrefix(mediaKey, prefix)
  	ext := path.Ext(rest)
  	if ext == "" || len(rest) <= len(ext) {
  		return "", ""
  	}
  	stem := strings.TrimSuffix(rest, ext)
  	return "/media/uploads/" + rest, "/media/thumbs/" + stem + ".jpg"
  }
  ```
In `services/feed-service/internal/feed/grpc_clients.go`:
- Inside `GRPCPostClient.GetPosts`, call `imgURL, thumbURL := MediaURLs(p.GetMediaKey())` and set `ImageURL: imgURL, ThumbURL: thumbURL`.

- [x] **Step 4: Run tests and `go vet`**

```bash
cd services/feed-service && go vet ./... && go test -race ./...
```
Expected: PASS.

- [x] **Step 5: Commit Task 4**

```bash
git add services/feed-service/ docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(feed-service): return image_url and thumb_url from gRPC media_key"
```

---

### Task 5: `lambdas/thumbnail` — pure Go resizer, Lambda entrypoint, local worker, build script, and CI

**Files:**
- Create: `lambdas/thumbnail/go.mod`, `lambdas/thumbnail/go.sum`
- Create: `lambdas/thumbnail/internal/thumb/thumb.go`, `lambdas/thumbnail/internal/thumb/thumb_test.go`
- Create: `lambdas/thumbnail/cmd/lambda/main.go`, `lambdas/thumbnail/cmd/lambda/main_test.go`
- Create: `lambdas/thumbnail/cmd/local/main.go`, `lambdas/thumbnail/cmd/local/main_test.go`
- Create: `lambdas/thumbnail/Dockerfile`
- Create: `scripts/build-thumbnail-lambda.sh`
- Modify: `.gitignore`
- Create: `.github/workflows/thumbnail-lambda.yml`
- Modify: `docs/learn/17-s3-presigned-uploads-and-lambda.md`

**Interfaces:**
- Produces:
  - Package `thumb` (`github.com/PhamNhatQuang207/snapshot/lambdas/thumbnail/internal/thumb`):
    - `ThumbKeyFor(uploadKey string) (string, bool)`
    - `Resize(r io.Reader) ([]byte, error)`
    - `ObjectStore` interface (`Get(ctx, bucket, key) (io.ReadCloser, error)`, `Put(ctx, bucket, key, contentType, cacheControl string, body []byte) error`)
    - `Processor` (`NewProcessor(store ObjectStore)`, `Process(ctx, bucket, key) error`)
  - Script `scripts/build-thumbnail-lambda.sh` → produces `lambdas/thumbnail/dist/thumbnail.zip` containing `bootstrap` (`linux/arm64`).

- [x] **Step 1: Initialize `lambdas/thumbnail/go.mod` and write failing tests**

Create `lambdas/thumbnail/go.mod` targeting `go 1.27.3` with:
- `github.com/aws/aws-lambda-go`
- `github.com/aws/aws-sdk-go-v2` + `config` + `service/s3` + `service/sqs`
- `golang.org/x/image` (for `webp` and `draw`)

Write failing unit tests in `lambdas/thumbnail/internal/thumb/thumb_test.go`:
- `TestThumbKeyFor`: `media/uploads/u1/p1.png` → `media/thumbs/u1/p1.jpg, true`; `media/thumbs/u1/p1.jpg` → `"", false`; `other/path.jpg` → `"", false`.
- `TestResize`:
  - JPEG `1200x800` → decoded JPEG `600x400`.
  - PNG `800x1600` (with alpha) → decoded JPEG `300x600`.
  - Small image `400x300` → not upscaled (`400x300` JPEG).
  - Corrupt bytes → error.
  - Dimension header > 8000 px (crafted minimal PNG header with width=9000, height=10) → error before full allocation.
- `TestProcessor_Process`:
  - Valid `media/uploads/u1/p1.png` → reads object, writes JPEG to `media/thumbs/u1/p1.jpg` with `ContentType: "image/jpeg"` and `CacheControl: "public, max-age=31536000, immutable"`.
  - `media/thumbs/u1/p1.jpg` → returns `nil` without reading or writing (loop guard).
  - Object > `5 MiB` → returns error without uploading.
- Also write `cmd/lambda/main_test.go` testing URL-encoded S3 key decoding (`media%2Fuploads%2Fu1%2Fp1.jpg` → `media/uploads/u1/p1.jpg`) and `cmd/local/main_test.go` testing `s3:TestEvent` ignore + record extraction.

- [x] **Step 2: Run tests to verify they fail**

```bash
cd lambdas/thumbnail && go test ./...
```
Expected: FAIL (missing implementation packages).

- [x] **Step 3: Implement `thumb.go`, `cmd/lambda/main.go`, `cmd/local/main.go`, `Dockerfile`, `build-thumbnail-lambda.sh`, `.gitignore`, and CI workflow**

1. `lambdas/thumbnail/internal/thumb/thumb.go`:
   - `const MaxInputBytes = 5 << 20`, `MaxDimension = 8000`, `MaxThumbEdge = 600`, `JPEGQuality = 85`, `ThumbCacheControl = "public, max-age=31536000, immutable"`.
   - `ThumbKeyFor(uploadKey string) (string, bool)`: accepts only `strings.HasPrefix(uploadKey, "media/uploads/")` with valid extension; swaps prefix to `"media/thumbs/"` and extension to `".jpg"`.
   - `Resize(r io.Reader) ([]byte, error)`:
     - Reads into `bytes.Reader` bounded by `io.LimitReader(r, MaxInputBytes+1)` (if `len > MaxInputBytes`, returns `"image exceeds maximum size"`).
     - Calls `image.DecodeConfig` (registering `image/jpeg`, `image/png`, `golang.org/x/image/webp` via blank imports) and rejects `cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxDimension || cfg.Height > MaxDimension`.
     - Rewinds reader, decodes via `image.Decode`, computes target size (no upscaling if `max(w,h) <= MaxThumbEdge`), draws onto `image.NewRGBA` with `draw.CatmullRom.Scale(...)` (composite over white background if PNG/WebP has alpha before JPEG encoding), encodes JPEG `Quality: 85`.
   - `S3ObjectStore`: wraps `*s3.Client` for `GetObject` and `PutObject`.
   - `Processor.Process(ctx, bucket, key)`: checks `ThumbKeyFor`, fetches via `store.Get`, resizes, uploads via `store.Put`.
2. `lambdas/thumbnail/cmd/lambda/main.go`:
   - Loads default AWS config once at init/startup, creates `Processor`, runs `lambda.Start` handling `events.S3Event`.
   - For each record: `key, err := url.QueryUnescape(rec.S3.Object.Key)`, calls `proc.Process(ctx, rec.S3.Bucket.Name, key)`. Returns first error so Lambda retries and routes failures to `snapshot-thumbnail-dlq`.
3. `lambdas/thumbnail/cmd/local/main.go`:
   - Requires `THUMBNAIL_QUEUE_URL`; loads AWS config; long-polls SQS (`WaitTimeSeconds: 10`), ignores `"Event": "s3:TestEvent"`, unmarshals `Records` (`s3.bucket.name`, `s3.object.key`), URL-unescapes key, calls `proc.Process`, deletes message on success (leaves message on error for retry/DLQ). Shuts down cleanly on `SIGTERM`/`SIGINT`.
4. `lambdas/thumbnail/Dockerfile`:
   - Multi-stage `golang:1.27-alpine` → `gcr.io/distroless/static-debian12:nonroot` (`USER 65532:65532`) building `./cmd/local`.
5. `scripts/build-thumbnail-lambda.sh` (`chmod +x`):
   ```bash
   #!/usr/bin/env bash
   set -euo pipefail
   cd "$(dirname "$0")/../lambdas/thumbnail"
   mkdir -p dist
   rm -f dist/bootstrap dist/thumbnail.zip
   CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -trimpath -ldflags="-s -w" -o dist/bootstrap ./cmd/lambda
   if command -v zip >/dev/null 2>&1; then
     (cd dist && zip -q -9 thumbnail.zip bootstrap)
   else
     python3 -c 'import zipfile; z = zipfile.ZipFile("dist/thumbnail.zip", "w", zipfile.ZIP_DEFLATED); z.write("dist/bootstrap", "bootstrap"); z.close()'
   fi
   rm -f dist/bootstrap
   echo "built lambdas/thumbnail/dist/thumbnail.zip"
   ```
6. `.gitignore`: add `lambdas/thumbnail/dist/` (already has `dist/`, verify `git status` never tracks `lambdas/thumbnail/dist/thumbnail.zip`).
7. `.github/workflows/thumbnail-lambda.yml`:
   - Path-filtered on `lambdas/thumbnail/**`, `scripts/build-thumbnail-lambda.sh`, `.github/workflows/thumbnail-lambda.yml`.
   - Checks `go vet ./...`, `go test -race ./...`, and runs `scripts/build-thumbnail-lambda.sh`.

- [x] **Step 4: Run tests, `go vet`, and `scripts/build-thumbnail-lambda.sh`**

```bash
(cd lambdas/thumbnail && go vet ./... && go test -race -v ./...)
bash scripts/build-thumbnail-lambda.sh
ls -lh lambdas/thumbnail/dist/thumbnail.zip
```
Expected: all tests PASS and `lambdas/thumbnail/dist/thumbnail.zip` is created (~5 MB) and untracked by git.

- [x] **Step 5: Update note 17 & commit Task 5**

Update `## How it's wired here` in `docs/learn/17-s3-presigned-uploads-and-lambda.md` to document `lambdas/thumbnail/` (`internal/thumb`, `cmd/lambda`, `cmd/local`, `provided.al2023`/`arm64` zip build, decompression-bomb guard, loop prevention).

```bash
git add lambdas/thumbnail/ scripts/build-thumbnail-lambda.sh .gitignore .github/workflows/thumbnail-lambda.yml docs/learn/17-s3-presigned-uploads-and-lambda.md docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(lambda): Go thumbnail processor, Lambda entrypoint, local worker and CI"
```

---

### Task 6: Frontend — photo picker, preview, 3-step upload, thumbnail fallback, and Vite proxy

**Files:**
- Modify: `frontend/vite.config.ts`
- Modify: `frontend/src/api.ts`
- Modify: `frontend/src/App.tsx`, `frontend/src/index.css`
- Modify: `frontend/src/App.test.tsx`

**Interfaces:**
- Consumes: `POST /api/posts/upload-url`, `PUT <presigned_url>`, `POST /api/posts { caption, media_key? }`, `Post.{image_url, thumb_url}` from Tasks 3–4.
- Produces:
  - `api.ts`: `requestUploadUrl(contentType, sizeBytes, token)`, `uploadFileToPresignedUrl(uploadUrl, file)`, `createPost(caption, token, mediaKey?)`.
  - `App.tsx`: photo composer UI + stage image rendering (`thumb_url` → one-shot fallback to `image_url` on `error`).

- [x] **Step 1: Write failing tests in `frontend/src/App.test.tsx`**

Add tests covering:
1. Selecting a disallowed file (e.g. `image/gif`) or > 5 MiB file shows a clear error banner without calling `/api/posts/upload-url`.
2. Selecting a valid JPEG shows preview + Remove button; submitting runs `POST /api/posts/upload-url` → `PUT upload_url` (with `Content-Type: image/jpeg`) → `POST /api/posts { caption, media_key }`, clears caption & photo selection, and displays the new post's thumbnail.
3. Rendering a post with `thumb_url` and `image_url` shows `<img src={thumb_url} ...>`; firing an `error` event on that `<img>` swaps `src` once to `image_url`.
4. Text-only posts continue to submit `{ caption }` with no upload-url call.

- [x] **Step 2: Run tests to verify they fail**

```bash
bash -c 'if [ -s "$HOME/.nvm/nvm.sh" ]; then source "$HOME/.nvm/nvm.sh" && nvm use "$(cat frontend/.nvmrc)" >/dev/null; fi && cd frontend && npm test'
```
Expected: new tests FAIL.

- [x] **Step 3: Implement `vite.config.ts`, `api.ts`, `App.tsx`, and `index.css`**

1. `frontend/vite.config.ts`: add proxy rule:
   ```ts
   '/media': {
     target: 'http://localhost:5000',
     rewrite: (path) => `/snapshot-media${path}`,
   },
   ```
2. `frontend/src/api.ts`:
   - Extend `Post`:
     ```ts
     export type Post = {
       id: string
       author_id?: string
       caption: string
       image_url?: string
       thumb_url?: string
       created_at: string
     }
     ```
   - Add `requestUploadUrl(contentType: string, sizeBytes: number, token: string): Promise<{ upload_url: string; media_key: string }>`.
   - Add `uploadFileToPresignedUrl(uploadUrl: string, file: File): Promise<void>` calling `fetch(uploadUrl, { method: 'PUT', headers: { 'Content-Type': file.type }, body: file })`.
   - Update `createPost(caption: string, token: string, mediaKey?: string)`: sends `{ caption }` when `!mediaKey`, or `{ caption, media_key: mediaKey }`.
3. `frontend/src/App.tsx` & `frontend/src/index.css`:
   - Add `photoFile` + `photoPreviewUrl` state with `URL.createObjectURL` cleanup (`useEffect` / `removePhoto`).
   - Validate `['image/jpeg', 'image/png', 'image/webp']` and `file.size <= 5 * 1024 * 1024`.
   - In `onSubmitPost`: if `photoFile` is set, call `withToken((t) => requestUploadUrl(photoFile.type, photoFile.size, t))` → `uploadFileToPresignedUrl` → `withToken((t) => createPost(caption, t, media_key))`; otherwise `createPost(caption, t)`.
   - Extract a small `PostImage` helper component managing `src = thumbUrl || imageUrl` and switching once to `imageUrl` on `onError` (resetting when `thumbUrl`/`imageUrl` props change). Add styles in `index.css` for `.composer-photo-row`, `.composer-photo-preview`, `.stage-card-photo` (relative positioning, full-bleed `object-fit: cover` `.stage-photo-img` under `.stage-top` and `.stage-scrim` with higher z-index so header/caption remain readable on desktop and mobile).

- [x] **Step 4: Run Vitest, oxlint, and Vite build**

```bash
bash -c 'if [ -s "$HOME/.nvm/nvm.sh" ]; then source "$HOME/.nvm/nvm.sh" && nvm use "$(cat frontend/.nvmrc)" >/dev/null; fi && cd frontend && npm test && npm run lint && npm run build'
```
Expected: all tests PASS, 0 lint errors, build succeeds.

- [x] **Step 5: Commit Task 6**

```bash
git add frontend/ docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(frontend): photo picker, S3 presigned upload and thumbnail display"
```

---

### Task 7: Local full stack (`docker-compose.yml`), sample fixtures, `scripts/seed.sh`, and Playwright proof

**Files:**
- Modify: `docker-compose.yml`
- Create: `scripts/fixtures/saigon-sunrise.jpg`, `scripts/fixtures/eks-cluster.jpg` (two tiny valid JPEGs, < 15 KiB each, ~800×600 so thumbnails actually resize down to 600 px)
- Modify: `scripts/seed.sh`
- Modify: `docs/learn/17-s3-presigned-uploads-and-lambda.md`

**Interfaces:**
- Consumes: `post-service` (`MEDIA_BUCKET`, `MEDIA_PUBLIC_ENDPOINT`), `lambdas/thumbnail/Dockerfile` (`thumbnail-worker`), Vite `/media` proxy.
- Produces: Working `docker compose up -d --build && ./scripts/seed.sh http://localhost:5173` end-to-end with real photos and resized thumbnails, proven in a browser via Playwright.

- [x] **Step 1: Wire `MEDIA_BUCKET`, `MEDIA_PUBLIC_ENDPOINT`, and `thumbnail-worker` into `docker-compose.yml`**

- In `post-service` environment:
  ```yaml
  MEDIA_BUCKET: snapshot-media
  MEDIA_PUBLIC_ENDPOINT: http://localhost:5000
  ```
- Add `thumbnail-worker`:
  ```yaml
  thumbnail-worker:
    build:
      context: .
      dockerfile: lambdas/thumbnail/Dockerfile
    environment:
      AWS_ENDPOINT_URL: http://moto:5000
      AWS_REGION: ap-southeast-1
      AWS_ACCESS_KEY_ID: test
      AWS_SECRET_ACCESS_KEY: test
      THUMBNAIL_QUEUE_URL: http://moto:5000/123456789012/snapshot-thumbnails
    depends_on:
      moto:
        condition: service_healthy
      aws-setup:
        condition: service_completed_successfully
  ```

- [x] **Step 2: Create 2 small valid JPEG fixtures in `scripts/fixtures/` and update `scripts/seed.sh`**

- Generate two tiny valid 800×600 JPEG images (`scripts/fixtures/saigon-sunrise.jpg` and `scripts/fixtures/eks-cluster.jpg`, clean color gradients, ~5–10 KiB each).
- Update `scripts/seed.sh`:
  - Map the first two captions (`"Sunrise over the Saigon river"`, `"Hello from EKS in Singapore"`) to those two fixture files; keep the other 3 captions text-only.
  - When creating a caption that has a fixture:
    1. Call `POST $base/api/posts/upload-url` with `{"content_type":"image/jpeg","size_bytes":<file_bytes>}` (note: when `seed.sh` runs locally with `base=http://localhost:5173`, `upload_url` points directly to `http://localhost:5000/...` which is reachable from the host just like on AWS!).
    2. `curl -fsS -X PUT -H "Content-Type: image/jpeg" --data-binary @"$fixture" "$upload_url"`.
    3. `POST $base/api/posts` with `{ caption, media_key }`.
  - After checking feed and notifications, verify every Alice post with a non-empty `thumb_url` returns HTTP `200` from `"$base$thumb_url"` (polling up to 60 seconds so both `thumbnail-worker` locally and Lambda on AWS have time to finish).
  - Preserve idempotency: a second `seed.sh` run skips existing captions (`0 new`) and still verifies `thumb_url` returns `200`.

- [x] **Step 3: Start local stack + run `seed.sh` twice**

```bash
docker compose down -v
docker compose up -d --build
# Ensure test DB exists for integration checks if needed, and run seed twice:
./scripts/seed.sh http://localhost:5173
./scripts/seed.sh http://localhost:5173
```
Expected: both runs exit 0; first prints `(5 new)` and verifies photo thumbnails return `200`; second prints `(0 new)` and still verifies thumbnails return `200`.

- [x] **Step 4: Prove in a real browser (Playwright) & record results in note 17**

Start Vite dev server (`cd frontend && npm run dev`), open Playwright against `http://localhost:5173`:
1. Confirm seeded photo posts show `thumb_url` (`/media/thumbs/...jpg`) with `naturalWidth > 0` (`<= 600 px`).
2. Log in as Alice, upload a PNG/JPEG photo in **New moment** with a caption, click Post, confirm the post card renders the image immediately (fallback if needed, then `/media/thumbs/...jpg` returns `200` in Moto).
3. Log in as Bob (separate browser context), open **Home Feed**, confirm Alice's new photo post and thumbnail appear there too.
4. Check `GET /api/posts/upload-url` without token → `401`.
5. Clean up local Vite process and `docker compose down`, record the `### Local proof (2026-12-04)` table in `docs/learn/17-s3-presigned-uploads-and-lambda.md`.

- [x] **Step 5: Commit Task 7**

```bash
git add docker-compose.yml scripts/fixtures/ scripts/seed.sh docs/learn/17-s3-presigned-uploads-and-lambda.md docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(local): wire thumbnail-worker, photo seed fixtures and local proof"
```

---

### Task 8: AWS Terraform (`media.tf`, `edge.tf`, `identity.tf`, `addons.tf`), scripts, and CI (no apply)

**Files:**
- Create: `infra/env/media.tf`
- Modify: `infra/env/edge.tf`, `infra/env/identity.tf`, `infra/env/addons.tf`, `infra/env/outputs.tf`
- Modify: `scripts/up.sh`, `scripts/verify-clean.sh`, `scripts/verify-clean_test.sh`
- Modify: `.github/workflows/terraform.yml`
- Modify: `docs/learn/17-s3-presigned-uploads-and-lambda.md`

**Interfaces:**
- Consumes: `lambdas/thumbnail/dist/thumbnail.zip` built by `scripts/build-thumbnail-lambda.sh` (Task 5).
- Produces:
  - `infra/env/media.tf`: `aws_s3_bucket.media`, OAC policy, CORS, lifecycle, `aws_sqs_queue.thumbnail_dlq`, `aws_cloudwatch_log_group.thumbnail`, `aws_iam_role.thumbnail_lambda`, `aws_lambda_function.thumbnail`, `aws_lambda_function_event_invoke_config.thumbnail`, `aws_lambda_permission.s3_thumbnail`, `aws_s3_bucket_notification.media`.
  - `infra/env/edge.tf`: CloudFront `"media"` origin + OAC + `/media/*` `ordered_cache_behavior` + `403`/`404` `custom_error_response` (`error_caching_min_ttl = 0`).
  - `infra/env/identity.tf` & `addons.tf`: `post-service` S3 `media/uploads/*` permissions and `env.MEDIA_BUCKET`.
  - `infra/env/outputs.tf`: `media_bucket`, `thumbnail_lambda_name`, `thumbnail_dlq_url`.
  - Updated `scripts/verify-clean.sh` checking `S3 buckets`, `Lambda functions`, `CloudWatch log groups` alongside existing checks.

- [x] **Step 1: Write failing tests in `scripts/verify-clean_test.sh`**

Teach the fake `aws` in `scripts/verify-clean_test.sh` to respond to:
- `"s3api list-buckets"` (returning `BUCKETS` env var, e.g. `snapshot-tfstate-668302078083`, `snapshot-media-668302078083`, `snapshot-web-668302078083`)
- `"lambda list-functions"` (returning `LAMBDAS` env var)
- `"logs describe-log-groups"` (returning `LOG_GROUPS` env var)

Add test cases:
- leftover `snapshot-media-123` bucket → `LEFT: S3 buckets: snapshot-media-123`, exit 1
- permanent `snapshot-tfstate-123` bucket alone → clean, exit 0
- leftover Lambda `snapshot-thumbnail` → `LEFT: Lambda functions: snapshot-thumbnail`, exit 1
- leftover log group `/aws/lambda/snapshot-thumbnail` → `LEFT: CloudWatch log groups: /aws/lambda/snapshot-thumbnail`, exit 1

Run `bash scripts/verify-clean_test.sh` and confirm the new cases FAIL.

- [x] **Step 2: Update `scripts/verify-clean.sh` and re-run tests**

Add to `scripts/verify-clean.sh`:
- `leftover_buckets`: filters `aws s3api list-buckets --query 'Buckets[].Name' --output text` for names starting with `snapshot-web-` or `snapshot-media-` (explicitly leaving `snapshot-tfstate-*` untouched).
- `check "Lambda functions" aws lambda list-functions --query "Functions[?starts_with(FunctionName, 'snapshot')].FunctionName" --output text`
- `check "CloudWatch log groups" aws logs describe-log-groups --log-group-name-prefix /aws/lambda/snapshot --query 'logGroups[].logGroupName' --output text`

Run `bash scripts/verify-clean_test.sh`. Expected: all `ok`.

- [x] **Step 3: Write `infra/env/media.tf` and update `edge.tf`, `identity.tf`, `addons.tf`, `outputs.tf`**

1. `infra/env/media.tf`:
   - `locals { thumbnail_zip_path = "${path.module}/../../lambdas/thumbnail/dist/thumbnail.zip" }`.
   - `aws_s3_bucket.media` (`bucket = "${var.name}-media-${data.aws_caller_identity.current.account_id}"`, `force_destroy = true`) + `aws_s3_bucket_public_access_block.media` (all 4 `true`).
   - `aws_cloudfront_origin_access_control.media` + `aws_s3_bucket_policy.media` allowing `cloudfront.amazonaws.com` `s3:GetObject` on `${aws_s3_bucket.media.arn}/media/*` with `AWS:SourceArn = aws_cloudfront_distribution.this.arn`.
   - `aws_s3_bucket_cors_configuration.media`: `allowed_origins = ["https://${aws_cloudfront_distribution.this.domain_name}"]`, `allowed_methods = ["GET", "HEAD", "PUT"]`, `allowed_headers = ["*"]`, `expose_headers = ["ETag"]`, `max_age_seconds = 3600`.
   - `aws_s3_bucket_lifecycle_configuration.media`: rule `abort-incomplete-multipart-uploads`, status `"Enabled"`, `abort_incomplete_multipart_upload { days_after_initiation = 1 }`.
   - `aws_sqs_queue.thumbnail_dlq` (`name = "${var.name}-thumbnail-dlq"`, `message_retention_seconds = 1209600`).
   - `aws_cloudwatch_log_group.thumbnail` (`name = "/aws/lambda/${var.name}-thumbnail"`, `retention_in_days = 7`).
   - `aws_iam_role.thumbnail_lambda` (`name = "${var.name}-thumbnail-lambda"`) + `aws_iam_role_policy.thumbnail_lambda` with the exact 4 least-privilege statements (`s3:GetObject` on `media/uploads/*`, `s3:PutObject` on `media/thumbs/*`, `sqs:SendMessage` on `thumbnail_dlq`, `logs:CreateLogStream` + `logs:PutLogEvents` on `${aws_cloudwatch_log_group.thumbnail.arn}:*`).
   - `aws_lambda_function.thumbnail` (`provided.al2023`, `bootstrap`, `arm64`, 256 MB, 30s timeout, `filename = local.thumbnail_zip_path`, `source_code_hash = fileexists(local.thumbnail_zip_path) ? filebase64sha256(local.thumbnail_zip_path) : null`, `depends_on = [aws_cloudwatch_log_group.thumbnail, aws_iam_role_policy.thumbnail_lambda]`).
   - `aws_lambda_function_event_invoke_config.thumbnail`: `maximum_retry_attempts = 2`, `destination_config { on_failure { destination = aws_sqs_queue.thumbnail_dlq.arn } }`.
   - `aws_lambda_permission.s3_thumbnail` + `aws_s3_bucket_notification.media` (`filter_prefix = "media/uploads/"`, `depends_on = [aws_lambda_permission.s3_thumbnail]`).
2. `infra/env/edge.tf`:
   - Add `origin { origin_id = "media", domain_name = aws_s3_bucket.media.bucket_regional_domain_name, origin_access_control_id = aws_cloudfront_origin_access_control.media.id }`.
   - Add `ordered_cache_behavior` for `/media/*` before or after `/api/*` (`target_origin_id = "media"`, `viewer_protocol_policy = "redirect-to-https"`, `allowed_methods = ["GET", "HEAD"]`, `cached_methods = ["GET", "HEAD"]`, `cache_policy_id = data.aws_cloudfront_cache_policy.caching_optimized.id`, `compress = true`).
   - Add `custom_error_response` for `error_code = 403` and `error_code = 404` with `error_caching_min_ttl = 0` (leaving `response_code` and `response_page_path` unset so API JSON 404s stay untouched).
3. `infra/env/identity.tf`:
   - Add `{ actions = ["s3:PutObject", "s3:GetObject"], resources = ["${aws_s3_bucket.media.arn}/media/uploads/*"] }` to `post-service` permissions.
4. `infra/env/addons.tf`:
   - Add `{ name = "env.MEDIA_BUCKET", value = aws_s3_bucket.media.bucket }` to `post-service` parameters.
5. `infra/env/outputs.tf`:
   - Export `media_bucket`, `thumbnail_lambda_name`, `thumbnail_dlq_url`.

- [x] **Step 4: Update `scripts/up.sh` and `.github/workflows/terraform.yml`**

1. In `scripts/up.sh`:
   - Run `scripts/build-thumbnail-lambda.sh` right before `terraform -chdir=infra/env apply`.
   - In step 4 API readiness check, also check `upload_code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "https://$domain/api/posts/upload-url")"` expects `401`.
2. In `.github/workflows/terraform.yml`:
   - Add `"lambdas/thumbnail/**"` and `"scripts/build-thumbnail-lambda.sh"` to `on.pull_request.paths` and `on.push.paths`.
   - In the `validate` job (before `terraform validate` when `matrix.dir == 'infra/env'`) and in the `checkov` job (before `checkov`), install Go with `actions/setup-go` (`go-version-file: lambdas/thumbnail/go.mod`) and run `bash scripts/build-thumbnail-lambda.sh` from the repository root so `lambdas/thumbnail/dist/thumbnail.zip` exists during `validate` and `checkov`.

- [x] **Step 5: Run Terraform static checks and `terraform plan` against `quang-son-free-acc` (plan file outside repo)**

```bash
bash scripts/build-thumbnail-lambda.sh
(cd infra/env && terraform fmt -check && terraform validate && tflint)
AWS_PROFILE=quang-son-free-acc terraform -chdir=infra/env init -input=false >/dev/null
AWS_PROFILE=quang-son-free-acc terraform -chdir=infra/env plan -out=/tmp/m4.tfplan
rm -f /tmp/m4.tfplan
```
Expected: `fmt`, `validate`, `tflint` pass; `terraform plan` shows clean additions (no errors, no unexpected destroys). Show the plan summary to the owner.

- [x] **Step 6: Update note 17 & commit Task 8**

Document the AWS Terraform wiring (`media.tf`, CloudFront `/media/*` + `error_caching_min_ttl = 0`, Pod Identity S3 access, `verify-clean.sh` additions) in `docs/learn/17-s3-presigned-uploads-and-lambda.md`.

```bash
git add infra/env/ scripts/up.sh scripts/verify-clean.sh scripts/verify-clean_test.sh .github/workflows/terraform.yml docs/learn/17-s3-presigned-uploads-and-lambda.md docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md
git commit -m "feat(infra): S3 media bucket, thumbnail Lambda, CloudFront /media/* and clean checks"
```

---

### Task 9: Whole-branch review, push, and AWS live verification (`make up` → proof → `make down`)

- [ ] **Step 1: Fresh whole-branch review**

Dispatch a fresh code reviewer against `origin/main..HEAD`, the spec (`docs/superpowers/specs/2026-12-04-milestone-4-photo-uploads-design.md`), this plan, and `Review Focus`. Fix any Critical or Important findings test-first, rerun affected test suites, and report all findings/fixes/deferred items to the owner.

- [ ] **Step 2: ASK, then push (`git push origin HEAD:main`)**

Wait for all CI workflows (`proto`, `post-service`, `feed-service`, `frontend`, `terraform`, `thumbnail-lambda`) to pass and for the CI image-tag bump commits, then `git pull --rebase origin main`.

- [ ] **Step 3: ASK, then `AWS_PROFILE=quang-son-free-acc make up`**

Expected: `thumbnail.zip` builds, `terraform apply` succeeds cleanly, `seed.sh` uploads the 2 fixture photos and confirms `/media/thumbs/...jpg` returns `200`, CloudFront URL prints.

- [ ] **Step 4: Prove it on AWS & record in note 17's `### AWS proof (2026-12-04)` table**

- Verify seeded photo posts render thumbnails from `https://<cloudfront>/media/thumbs/...jpg`.
- Log in as Alice in a browser, upload a new photo + caption, confirm thumbnail loads and appears in Bob's Home Feed.
- Verify `POST /api/posts/upload-url` without token / with ID token returns `401`.
- Upload a tiny invalid/corrupt byte payload directly to `s3://<media_bucket>/media/uploads/probe/bad.jpg` (using `aws s3 cp`) and verify after Lambda retries that the failure event arrives in `snapshot-thumbnail-dlq` (and clean up the test message/object or let `make down` wipe both).
- Verify `kubectl -n snapshot get pods` shows `0` restarts.

- [ ] **Step 5: ASK, then `AWS_PROFILE=quang-son-free-acc make down`**

Expected: `Destroy complete!` and `verify-clean.sh` outputs `clean: nothing billable left` (zero leftover S3 buckets, Lambda functions, log groups, SQS queues, or IAM roles).

---

### Task 10: Wrap up

- [ ] **Step 1: Finish learning note 17 (`docs/learn/17-s3-presigned-uploads-and-lambda.md`)**

Ensure `## Interview talking points` covers:
- Presigned URLs vs proxying uploads through backend pods/ALB (and how `Content-Type` + `Content-Length` + key prefix ownership protect the bucket).
- S3 → Lambda directly vs S3 → SQS → Lambda (why direct S3 events fit here, and when big tech inserts SQS for burst smoothing and backpressure).
- CloudFront `error_caching_min_ttl = 0` on 403/404 + UI fallback (`thumb_url` → `image_url`) for eventual consistency right after upload.
- How `make down` cleans up non-empty S3 buckets (`force_destroy = true`), Lambda log groups, and DLQs without touching `snapshot-tfstate-*`.

- [ ] **Step 2: Update `CLAUDE.md` and `README.md`**

- Mark **Milestone 4** complete in `CLAUDE.md` and `README.md`, set next milestone to **observability**, update `Latest plan` to `docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md`.
- Add `lambdas/thumbnail/` and `scripts/build-thumbnail-lambda.sh` to the layout and add the `lambdas/thumbnail` test command (`cd lambdas/thumbnail && go vet ./... && go test -race ./...`).
- Update `How it runs on AWS` in `README.md` to show `/media/*` → S3 media bucket and `S3 upload → thumbnail Lambda → snapshot-thumbnail-dlq`.
- Link note `17` and the Milestone 4 spec/plan in `README.md`.

- [ ] **Step 3: Commit (`docs: complete Milestone 4`), show unpushed commits, and ASK before pushing**

```bash
git add docs/learn/17-s3-presigned-uploads-and-lambda.md docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md CLAUDE.md README.md
git commit -m "docs: complete Milestone 4"
git log --oneline origin/main..HEAD
```
