# Milestone 4: Photo uploads and thumbnail Lambda — design

Date: 2026-12-04. Status: draft for owner approval.
Parent spec (binding): `2026-10-26-devops-learning-platform-design.md` §4–5 ("Photo upload: frontend asks post-service for a presigned S3 URL, uploads directly to S3; S3 event triggers the Go Lambda which writes a thumbnail" and "`/media/*` → S3 (photos + thumbnails, private, via OAC)").
Agreed order of remaining milestones: **photo uploads and thumbnail Lambda (this)** → observability → HPA and resilience demos → Ansible.

## 1. Intent

Today Snapshot posts are text-only. Adding photos exercises three core big-tech storage and compute patterns that haven't been built yet:

- **Direct-to-object-storage uploads (Presigned URLs):** browsers never push megabytes of image bytes through application pods or the load balancer. `post-service` enforces permissions, format, and size constraints, then issues a short-lived signed S3 PUT URL so the browser uploads straight to S3.
- **Event-driven serverless compute (S3 → Lambda):** resizing images happens asynchronously outside the HTTP request path. Uploading an original photo into S3 automatically invokes a Go AWS Lambda function, which writes a resized thumbnail to a separate prefix without touching the database.
- **Private origin serving (CloudFront OAC):** the S3 media bucket blocks all public access; CloudFront serves `/media/*` through Origin Access Control with long-lived immutable caching.

Local development keeps working end-to-end without AWS by running the exact same Go thumbnail-processing package inside a local Docker worker triggered by Moto's S3 → SQS notifications.

## 2. Decisions made with the owner

| # | Decision | Owner's choice |
|---|---|---|
| D1 | Photo requirement on posts | **Optional.** Text-only posts remain supported; users can optionally attach a JPEG, PNG, or WebP photo (≤ 5 MiB) to a post. `seed.sh` uploads sample photos so every session demonstrates real images and thumbnails immediately. |
| D2 | Local thumbnailing | **Full local flow via shared Go package.** `lambdas/thumbnail/internal/thumb` holds pure Go resize logic shared between AWS Lambda (`cmd/lambda`) and a local Docker worker (`cmd/local`) consuming Moto S3 → SQS events. |
| D3 | AWS Lambda trigger & packaging | **Approach A: Direct S3 Event Notification → Go Lambda packaged as a Zip (`provided.al2023`, `arm64`).** Matches the parent spec, starts fast, avoids modifying `infra/bootstrap` for a new ECR repository, and routes failed async invocations to `snapshot-thumbnail-dlq`. |

## 3. Goals

1. Logged-in users can request a short-lived presigned S3 PUT URL (`POST /api/posts/upload-url`) locked to an allowed image MIME type and declared byte size (≤ 5 MiB), upload the image directly to S3, and attach `media_key` when creating a post (`POST /api/posts`).
2. `post-service` validates ownership (`media_key` must belong to the caller's `sub`) and verifies object existence in S3 (`HeadObject`) before saving a post with `media_key`.
3. `proto/snapshot/post/v1/post.proto` and `feed-service` carry `media_key` over gRPC so both `All Posts` (`GET /api/posts`) and `Home Feed` (`GET /api/feed`) return `image_url` and `thumb_url`.
4. Uploading into `media/uploads/<user_id>/<photo_id>.<ext>` triggers the Go thumbnail Lambda (`lambdas/thumbnail`) on AWS (or `thumbnail-worker` locally) to write a ≤ 600 px JPEG thumbnail at `media/thumbs/<user_id>/<photo_id>.jpg` without triggering a loop.
5. Failed Lambda invocations retry twice and land on an SQS dead-letter queue (`snapshot-thumbnail-dlq`).
6. The React composer supports choosing, previewing, removing, and uploading a photo; post cards display `thumb_url` and fall back cleanly to `image_url` if the thumbnail is still being generated.
7. `infra/env` provisions the private S3 media bucket, CORS, CloudFront `/media/*` origin/behavior, Lambda function, DLQ, log group, IAM roles, and `post-service` Pod Identity permissions cleanly; `make down` and `verify-clean.sh` remove and verify all of them.
8. A learning note, `docs/learn/17-s3-presigned-uploads-and-lambda.md`, following the standard headings.

## 4. Non-goals

- Multiple photos per post (carousels), video uploads, user avatar uploads, or client-side image cropping/filters.
- Signed CloudFront URLs or cookies (once attached to a post, media is readable over `/media/*` just as `GET /api/posts` is public).
- Post deletion or garbage-collecting abandoned uploads beyond an S3 lifecycle rule expiring incomplete multipart uploads after 1 day.
- Image content moderation, EXIF/GPS metadata extraction, or likes/comments (deferred or out of scope).
- Updating `infra/bootstrap` (no new ECR repository or bootstrap changes).

## 5. Anti-goals (failure even if it "works")

- Image bytes proxied through `post-service`, `feed-service`, or the ALB.
- Public S3 bucket ACLs or public `s3:GetObject` bucket policies; all public reads go through CloudFront OAC.
- Writing thumbnails back into `media/uploads/` (infinite S3 → Lambda trigger loop).
- Trusting arbitrary `media_key` strings from clients (allowing one user to attach another user's photo, path traversal, or saving posts pointing to objects that were never uploaded).
- Committing compiled Lambda binaries or `thumbnail.zip` artifacts to Git.
- S3 buckets, Lambda functions, or CloudWatch log groups surviving `make down` or failing to be detected by `verify-clean.sh`.

## 6. Constraints

- **Allowed upload formats & sizes:**
  - `image/jpeg` → `.jpg`
  - `image/png` → `.png`
  - `image/webp` → `.webp`
  - Size: `1` to `5,242,880` bytes (`5 MiB`).
  - Presigned PUT URL lifetime: `5 minutes`.
- **Thumbnail output & safety:**
  - Output format: JPEG (`quality = 85`), longest edge capped at `600 px` (aspect ratio preserved; images already ≤ `600 px` on both sides are not upscaled).
  - Decompression-bomb guard: `image.DecodeConfig` rejects images exceeding `8000 × 8000` pixels before full pixel decode.
  - Response metadata on written thumbnails: `Content-Type: image/jpeg` and `Cache-Control: public, max-age=31536000, immutable`.
  - Pure Go imaging (`image/jpeg`, `image/png`, `golang.org/x/image/webp`, `golang.org/x/image/draw`) with `CGO_ENABLED=0` for single-command `linux/arm64` cross-compilation.
- **AWS Free plan & cost:** Region `ap-southeast-1`, everything lives in `infra/env` (disposable). S3, Lambda (`provided.al2023`, `arm64`, 256 MB), and CloudFront fall well within free-tier / pennies-per-session usage; hourly session cost remains ~$0.26/h.
- **Public repo & teardown rules:** All rules in `CLAUDE.md` apply (TDD, ask before apply/push/destroy, no secrets or Terraform state in Git, clean teardown).

## 7. Design

### 7.1 Upload, thumbnail, and serving flow

```text
1. Browser ──POST /api/posts/upload-url { content_type, size_bytes }──> post-service
           <── { upload_url, media_key } ──

2. Browser ──PUT upload_url (bytes, Content-Type)──> S3 media bucket (media/uploads/<sub>/<photo_id>.<ext>)
                                                           │
                                                 S3 ObjectCreated event
                                                           ▼
                                               Go Lambda (provided.al2023, arm64)
                                                           │ writes resized JPEG
                                                           ▼
                                                     media/thumbs/<sub>/<photo_id>.jpg

3. Browser ──POST /api/posts { caption, media_key }──> post-service (validates owner + S3 HeadObject → Postgres)

4. Viewing posts: Browser fetches https://<cloudfront>/media/thumbs/<sub>/<photo_id>.jpg
                  (on 404/error while Lambda is finishing, UI falls back once to /media/uploads/<sub>/<photo_id>.<ext>)
```

**S3 key layout:**
- Original upload: `media/uploads/<user_id>/<photo_id>.<ext>`
- Generated thumbnail: `media/thumbs/<user_id>/<photo_id>.jpg`

Keeping `media/` as the common root lets CloudFront route `/media/*` straight to the media bucket with zero URL rewriting, while S3 event notifications filter strictly on prefix `media/uploads/`.

### 7.2 `post-service` and database

- **Database schema (`services/post-service/internal/posts/schema.sql`):**
  - Add `media_key text NOT NULL DEFAULT ''` (and `ALTER TABLE posts.posts ADD COLUMN IF NOT EXISTS media_key text NOT NULL DEFAULT '';`) inside the existing transaction protected by `pg_advisory_xact_lock`.
- **Route `POST /api/posts/upload-url` (authenticated via `verifier.Require`):**
  - Request JSON: `{ "content_type": "image/jpeg", "size_bytes": 123456 }`.
  - Validation: `content_type` must be `image/jpeg`, `image/png`, or `image/webp`; `size_bytes` must be `1..5242880`. Invalid input returns `400 {"error":"..."}`.
  - Generates `photo_id = uuid.NewString()`, constructs `media_key = fmt.Sprintf("media/uploads/%s/%s%s", caller.Subject, photoID, ext)`.
  - Calls S3 presigner `PresignPutObject` with `Bucket = MEDIA_BUCKET`, `Key = media_key`, `ContentType = content_type`, `ContentLength = size_bytes`, expiry `5 * time.Minute`.
  - Returns `200 {"upload_url": "...", "media_key": "..."}`.
- **Route `POST /api/posts` (authenticated via `verifier.Require`):**
  - Request JSON: `{ "caption": "...", "media_key": "..." }` (`media_key` optional; empty string means text-only post).
  - If `media_key` is non-empty:
    - Must match `^media/uploads/<caller.Subject>/<uuid>\.(jpg|png|webp)$` (rejects any mismatch, traversal, or another user's `sub` with `400`).
    - Calls S3 `HeadObject` on `(MEDIA_BUCKET, media_key)`. Returns `400 {"error":"uploaded media not found"}` if missing (`NotFound` / `404`), and `500` on unexpected S3 errors.
  - Saves post with `media_key` and emits the unchanged `post.created` outbox event.
- **API response representation (`Post` JSON):**
  - `Post` responses from `POST /api/posts`, `GET /api/posts`, and `GET /api/feed` expose optional fields:
    - `image_url` (`omitempty`): `"/media/uploads/<user_id>/<photo_id>.<ext>"`
    - `thumb_url` (`omitempty`): `"/media/thumbs/<user_id>/<photo_id>.jpg"`
  - Derived deterministically from `media_key` (no extra DB columns required; when `media_key == ""`, both fields are omitted).
- **Configuration & interfaces:**
  - `MEDIA_BUCKET` environment variable (required at startup, failing fast like `AUTH_ISSUER` so misconfigured deployments never start silently broken).
  - `MEDIA_PUBLIC_ENDPOINT` (optional): when set (locally `http://localhost:5000`), the presigner uses an S3 client configured with that endpoint and path-style addressing so browsers can PUT directly to Moto from outside the Docker network, while `HeadObject` uses the regular `AWS_ENDPOINT_URL` (`http://moto:5000`).
  - Behind the scenes, `MediaStore` interface (`PresignUpload`, `Exists`) keeps HTTP handler tests fast and independent of S3/Moto.
  - `infra/env/edge.tf` already forwards `/api/posts/*` to `post-service`, so `POST /api/posts/upload-url` needs no new ALB listener rule.

### 7.3 gRPC (`proto/`) and `feed-service`

- Update `proto/snapshot/post/v1/post.proto`:
  ```protobuf
  message Post {
    string id = 1;
    string author_id = 2;
    string caption = 3;
    google.protobuf.Timestamp created_at = 4;
    string media_key = 5;
  }
  ```
- Regenerate `gen/go/` via `make proto` (`buf lint` + `buf breaking` safe because field tag `5` is purely additive).
- `post-service`'s gRPC server (`GetPosts`) populates `MediaKey`.
- `feed-service`'s gRPC client reads `p.GetMediaKey()` and derives `image_url` and `thumb_url` for `GET /api/feed` using the same deterministic rule.

### 7.4 Thumbnail processor (`lambdas/thumbnail/`)

A standalone Go module `github.com/PhamNhatQuang207/snapshot/lambdas/thumbnail`:

- **`internal/thumb`**:
  - `ThumbKeyFor(uploadKey string) (string, bool)`: accepts only `media/uploads/<rest>.<ext>`, returns `media/thumbs/<rest>.jpg, true`; returns `"", false` for anything else (defensive loop guard).
  - `Resize(r io.Reader) ([]byte, error)`: checks dimensions via `image.DecodeConfig` (rejects `width > 8000 || height > 8000` or `width <= 0 || height <= 0`), decodes JPEG/PNG/WebP, computes target dimensions (max longest edge `600`, no upscaling), scales with `golang.org/x/image/draw.CatmullRom`, encodes JPEG (`Quality: 85`).
  - `Processor.Process(ctx, bucket, key)`: skips non-upload keys, downloads at most `5 MiB + 1` bytes via `GetObject` (fails if object exceeds `5 MiB`), runs `Resize`, and uploads to `thumbKey` with `ContentType: "image/jpeg"` and `CacheControl: "public, max-age=31536000, immutable"`.
- **`cmd/lambda/main.go`**:
  - Uses `github.com/aws/aws-lambda-go/lambda` and `events.S3Event`.
  - URL-decodes `record.S3.Object.Key` (S3 event keys are URL-encoded, e.g., `%3A` or `+` for spaces) before calling `processor.Process`. Any non-nil error returns to Lambda so AWS retries asynchronously (2 attempts) and sends the event to `snapshot-thumbnail-dlq`.
- **`cmd/local/main.go`**:
  - Long-polls `THUMBNAIL_QUEUE_URL` in Moto, ignores S3's initial `s3:TestEvent` validation message, extracts S3 records, URL-decodes keys, calls `processor.Process`, and deletes the SQS message on success.
- **Packaging (`scripts/build-thumbnail-lambda.sh`):**
  - Builds `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -trimpath -ldflags="-s -w" -o bootstrap ./cmd/lambda` and packages `bootstrap` into `lambdas/thumbnail/dist/thumbnail.zip` (added to `.gitignore`).

### 7.5 Frontend (`frontend/`)

- **`api.ts`:**
  - `Post` type gains optional `image_url?: string` and `thumb_url?: string`.
  - `requestUploadUrl(contentType, sizeBytes, token)` → `POST /api/posts/upload-url`.
  - `uploadFileToPresignedUrl(uploadUrl, file)` → `PUT uploadUrl` with `Content-Type: file.type` header (throws readable error on non-2xx).
  - `createPost(caption, token, mediaKey?)` → sends `{ caption }` or `{ caption, media_key }`.
- **Composer (`App.tsx`):**
  - File input (`accept="image/jpeg,image/png,image/webp"`) paired with a clean button in the composer bar.
  - Client-side validation for MIME type (`image/jpeg`, `image/png`, `image/webp`) and size (`<= 5 * 1024 * 1024`), showing a clear error banner before network calls if invalid.
  - Object URL preview thumbnail + "Remove photo" button (properly revokes object URLs on change/unmount).
  - Submit sequence: if a photo is attached, request presigned URL → upload to S3 → create post; surface clear step errors without losing the user's caption or photo selection.
- **Post stage cards (`App.tsx`):**
  - When `thumb_url` or `image_url` is present, render the photo inside the stage card (`img` with `alt` caption/label) and keep the caption readable below/over the scrim.
  - Start with `thumb_url` (or `image_url` if `thumb_url` absent); `onError` falls back once to `image_url` so posts viewed within milliseconds of creation never appear broken while Lambda is running.
  - Text-only posts keep the existing gradient backdrop unchanged.
- **Vite dev proxy (`frontend/vite.config.ts`):**
  - Proxy `/media` → `http://localhost:5000` with `rewrite: (p) => '/snapshot-media' + p` so `/media/...` maps directly to Moto's `snapshot-media` bucket, matching CloudFront's `/media/*` path behavior.

### 7.6 Local development

- **`local/aws-setup.sh`:**
  - Creates S3 bucket `snapshot-media` in Moto (idempotent).
  - Applies CORS allowing `PUT` and `GET`/`HEAD` from `http://localhost:5173`.
  - Creates SQS DLQ `snapshot-thumbnails-dlq` and queue `snapshot-thumbnails` (redrive `maxReceiveCount: 5`), then configures `s3api put-bucket-notification-configuration` for `s3:ObjectCreated:*` filtered by prefix `media/uploads/` → `snapshot-thumbnails`.
- **`docker-compose.yml`:**
  - `post-service` receives `MEDIA_BUCKET=snapshot-media` and `MEDIA_PUBLIC_ENDPOINT=http://localhost:5000`.
  - New service `thumbnail-worker` builds `lambdas/thumbnail/Dockerfile` (distroless non-root binary built from `cmd/local`), depends on healthy `moto` and completed `aws-setup`, receives `AWS_ENDPOINT_URL=http://moto:5000` and `THUMBNAIL_QUEUE_URL=http://moto:5000/123456789012/snapshot-thumbnails`.
- **`local/moto-check/`:**
  - Add an S3/thumbnail integration test proving Moto executes presigned `PUT`, `HeadObject`, and prefix-filtered `s3:ObjectCreated:*` → SQS notification delivery.
- **`scripts/seed.sh`:**
  - Keeps the existing 5 Alice posts (with 2 of them carrying small committed sample JPEG fixtures in `scripts/fixtures/`, uploaded via `POST /api/posts/upload-url` → `PUT` → `POST /api/posts`) so both photo posts and text-only posts appear in every session.
  - Idempotent on rerun: skips uploading/posting captions Alice already has, and verifies `/media/thumbs/...jpg` for Alice's photo posts returns HTTP `200`.

### 7.7 AWS (`infra/env/`), CI/CD, and teardown

- **New `infra/env/media.tf`:**
  - `aws_s3_bucket.media` (`bucket = "${var.name}-media-${account_id}"`, `force_destroy = true`), public access block (all 4 true), OAC bucket policy allowing only `aws_cloudfront_distribution.this.arn` to `s3:GetObject` on `${bucket.arn}/media/*`.
  - `aws_s3_bucket_cors_configuration.media`: allows `PUT` (and `GET`, `HEAD`) from `https://${aws_cloudfront_distribution.this.domain_name}`, allowed headers `["*"]`, exposed headers `["ETag"]`, `max_age_seconds = 3600`.
  - `aws_s3_bucket_lifecycle_configuration.media`: aborts incomplete multipart uploads after 1 day.
  - `aws_sqs_queue.thumbnail_dlq` (`name = "${var.name}-thumbnail-dlq"`, 14-day retention).
  - `aws_cloudwatch_log_group.thumbnail` (`name = "/aws/lambda/${var.name}-thumbnail"`, `retention_in_days = 7`).
  - IAM role `aws_iam_role.thumbnail_lambda` (`name = "${var.name}-thumbnail-lambda"`, `lambda.amazonaws.com` trust) + least-privilege inline policy:
    - `s3:GetObject` on `${aws_s3_bucket.media.arn}/media/uploads/*`
    - `s3:PutObject` on `${aws_s3_bucket.media.arn}/media/thumbs/*`
    - `sqs:SendMessage` on `aws_sqs_queue.thumbnail_dlq.arn`
    - `logs:CreateLogStream`, `logs:PutLogEvents` on `${aws_cloudwatch_log_group.thumbnail.arn}:*`
  - `aws_lambda_function.thumbnail`:
    - `function_name = "${var.name}-thumbnail"`, `runtime = "provided.al2023"`, `handler = "bootstrap"`, `architectures = ["arm64"]`, `memory_size = 256`, `timeout = 30`.
    - `filename = local.thumbnail_zip_path` (`"${path.module}/../../lambdas/thumbnail/dist/thumbnail.zip"`), `source_code_hash = fileexists(local.thumbnail_zip_path) ? filebase64sha256(local.thumbnail_zip_path) : null`.
    - `depends_on = [aws_cloudwatch_log_group.thumbnail]` so Terraform owns and destroys the log group cleanly.
  - `aws_lambda_function_event_invoke_config.thumbnail`: `maximum_retry_attempts = 2`, `destination_config { on_failure { destination = aws_sqs_queue.thumbnail_dlq.arn } }`.
  - `aws_lambda_permission.s3_thumbnail` + `aws_s3_bucket_notification.media` (`lambda_function`, events `["s3:ObjectCreated:*"]`, `filter_prefix = "media/uploads/"`).
- **`infra/env/edge.tf`:**
  - Add `"media"` origin (`aws_s3_bucket.media.bucket_regional_domain_name`) using a dedicated `aws_cloudfront_origin_access_control.media` (or shared S3 OAC).
  - Add `ordered_cache_behavior` for `/media/*` (`target_origin_id = "media"`, `GET`/`HEAD`, `Managed-CachingOptimized`, `redirect-to-https`).
  - Set `custom_error_response` on CloudFront for `403` and `404` with `error_caching_min_ttl = 0` (leaving `response_code` and `response_page_path` unset so API JSON `404`s pass through intact while `/media/thumbs/*` never sticks to a 10s negative cache before Lambda finishes).
- **`infra/env/identity.tf` & `infra/env/addons.tf`:**
  - Grant `post-service` Pod Identity `s3:PutObject` and `s3:GetObject` on `${aws_s3_bucket.media.arn}/media/uploads/*`.
  - Pass `MEDIA_BUCKET = aws_s3_bucket.media.id` as an env var on the `post-service` Argo CD app.
- **`scripts/up.sh`:**
  - Run `scripts/build-thumbnail-lambda.sh` before `terraform apply` so `lambdas/thumbnail/dist/thumbnail.zip` is always built fresh before planning/applying.
  - Update step 4 probe: wait until `post-service` is ready (checked via `GET /api/posts` → `200` and `POST /api/posts/upload-url` → `401` without a token).
- **`scripts/verify-clean.sh` & `scripts/verify-clean_test.sh`:**
  - Check for leftover S3 buckets starting with `snapshot-web-` or `snapshot-media-` (explicitly excluding the permanent `snapshot-tfstate-*` bootstrap bucket).
  - Check for leftover Lambda functions starting with `snapshot`.
  - Check for leftover CloudWatch log groups with prefix `/aws/lambda/snapshot`.
  - Existing SQS and IAM role checks already catch `snapshot-thumbnail-dlq` and `snapshot-thumbnail-lambda`.
- **CI (`.github/workflows/`):**
  - New `thumbnail-lambda.yml` workflow triggered on `lambdas/thumbnail/**`, `scripts/build-thumbnail-lambda.sh`, and `.github/workflows/thumbnail-lambda.yml`: runs `go vet ./...`, `go test -race ./...`, and `scripts/build-thumbnail-lambda.sh`.
  - `terraform.yml` runs `scripts/build-thumbnail-lambda.sh` before `terraform validate` (so `local.thumbnail_zip_path` exists and `terraform validate` / `checkov` evaluate the real Lambda resource cleanly).

### 7.8 Proof (what "done" means)

| Claim | Proof |
|---|---|
| `post-service` upload URL & key validation | Go tests: invalid type/size → 400; unauthenticated `/api/posts/upload-url` → 401; valid request → presigned URL + `media/uploads/<sub>/<uuid>.<ext>`; `POST /api/posts` with another user's `media_key` or missing S3 object → 400; valid uploaded object → 201 with `image_url` + `thumb_url`. |
| gRPC & `feed-service` carry photos | `buf lint` + `buf breaking` pass; `post-service` gRPC and `feed-service` HTTP/gRPC tests verify `media_key` maps to `image_url` and `thumb_url`. |
| Pure Go thumbnailer | `lambdas/thumbnail` tests: JPEG, PNG, and WebP resize to ≤ 600 px keeping aspect ratio; small images are not upscaled; > 8000 px dimensions rejected; corrupt bytes return error; non-`media/uploads/` keys ignored; URL-encoded S3 event keys decoded. |
| Frontend upload & fallback | Vitest tests: file validation (type & 5 MiB), preview & remove, 3-step upload on submit, `thumb_url` rendering, and fallback to `image_url` on `img` error. |
| Local stack end-to-end | `docker compose up -d --build && ./scripts/seed.sh http://localhost:5173` exits 0 with seeded photo thumbnails returning `200`; Playwright browser test uploads a photo, sees thumbnail in `All Posts` and `Home Feed`. |
| AWS end-to-end | `make up` succeeds (seed photo thumbnails return `200`); browser uploads a photo on CloudFront and sees `/media/thumbs/...jpg`; uploading corrupt bytes under `media/uploads/` routes failure event to `snapshot-thumbnail-dlq`. |
| Clean teardown | `make down` destroys all resources; `verify-clean.sh` confirms no S3 media/web buckets, Lambda functions, Lambda log groups, SQS queues, or IAM roles remain. |

## 8. Approaches considered

1. **Approach A — Direct S3 Event Notification → Go Zip Lambda on AWS + shared Go package in local SQS worker (chosen, D3).** Minimal AWS resources, zero changes to `infra/bootstrap`, fast Go cold starts on `provided.al2023`/`arm64`, matches parent spec §5, and exercises the exact same resize code locally via Moto.
2. **Approach B — S3 → SQS → Lambda on AWS as well.** Identical trigger topology locally and on AWS, with built-in SQS buffering under heavy upload spikes, at the cost of extra Terraform queues/policies that aren't needed for a single-environment learning app.
3. **Approach C — Container-image Lambda pushed to ECR.** Unifies Docker/CI workflows across services and Lambda, but requires adding an ECR repo to `infra/bootstrap`, re-running `make bootstrap`, and slows cold starts for a tiny Go binary.
