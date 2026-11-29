# 10 · Protobuf, gRPC, and Buf

## What it is

Think of REST/JSON like mailing handwritten forms in envelopes: human-readable, flexible, and easy for browsers, but each side has to write its own validation and parsing code, and nothing stops someone from quietly renaming a JSON key and breaking another team.

**Protobuf (Protocol Buffers)** + **gRPC** is more like a shared, machine-checked contract:
- **Protobuf (`.proto` files)** defines the exact message fields and RPC methods in one place. Messages are encoded as compact binary bytes with numbered fields (`= 1`, `= 2`), not bulky text keys.
- **gRPC** sends those binary Protobuf messages over a persistent **HTTP/2** connection, giving you strongly typed client and server stubs generated directly from the `.proto` file.
- **Buf (`buf.yaml`, `buf.gen.yaml`)** is the modern toolchain around `.proto`: it lints style/versioning rules (`buf lint`), catches accidental breaking changes in PRs (`buf breaking`), and generates code consistently without memorizing long `protoc` flags.

## Why big tech uses it

- **Strict contracts across teams and languages:** One `.proto` file generates idiomatic Go, TypeScript, Java, or Python clients. If a field type changes, the compiler catches it at build time instead of failing in production.
- **Performance on internal hops:** Binary serialization is smaller and faster to parse than JSON, and HTTP/2 multiplexes many concurrent RPC calls over one TCP connection without re-handshaking.
- **Safe schema evolution in CI:** Field numbers (`1`, `2`, `3`) let old and new services talk safely during rolling updates as long as numbers are never reused or retyped. `buf breaking` enforces this automatically on pull requests.
- **Right tool for synchronous calls:** In Snapshot, we follow one clear rule of thumb: **use gRPC when the caller needs an answer right now** (e.g. `feed-service` asking `user-service` for followers or `post-service` for posts); **use SNS/SQS events when a service is only announcing something happened**.

## How it's wired here

- **Browser edge stays REST/JSON:** Browsers keep calling `/api/*` with JSON over HTTPS (CloudFront → ALB → port `8080`). Browser gRPC (`gRPC-Web`) is intentionally out of scope.
- **Service-to-service stays gRPC:** Internal calls between Go microservices run over port `9090` inside the cluster (never exposed on the ALB or CloudFront):
  - `proto/snapshot/user/v1/user.proto` → `UserService.GetFollowers`
  - `proto/snapshot/post/v1/post.proto` → `PostService.GetPosts`
- **Code generation (`buf.yaml` & `buf.gen.yaml`):** `make proto` runs `buf lint`, `buf generate`, and `go mod tidy`, writing generated Go stubs into a shared Go module at `gen/go/`.
- **CI guard (`.github/workflows/proto.yml`):** Every PR or push touching `proto/**` or `gen/go/**` runs `buf lint`, checks `buf breaking` against `origin/main`, regenerates `gen/go` to ensure generated files match `.proto`, and runs `go vet` / `go build`.

## Interview talking points

- "We keep REST/JSON at the public edge for browser simplicity and debuggability, and use gRPC internally where services need low-latency, strongly typed synchronous calls."
- "Protobuf compatibility relies on **field tags (numbers)**, not field names. You can add new optional fields safely, and `buf breaking` in CI blocks anyone from changing a field type or reusing a tag number."
- "We choose **gRPC vs. SNS/SQS** based on coupling: synchronous queries that block the caller's next step use gRPC with explicit deadlines; fire-and-forget notifications use events."
- "Preview of a Kubernetes gotcha we'll fix when deploying to EKS: because gRPC uses long-lived HTTP/2 connections, a standard Kubernetes `ClusterIP` Service only load-balances when a connection opens, sticking all traffic to one pod. We'll solve that with a Headless Service and client-side `round_robin`."

## How to tear down

Nothing is deployed on AWS in this step. All `.proto` contracts and generated Go stubs live in Git and can be regenerated cleanly anytime with:

```bash
make proto
```
