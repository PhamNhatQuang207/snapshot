# Stage 1: compile a static binary with the full Go toolchain.
# Build context must be the repo root (`docker build -f services/feed-service/Dockerfile .`)
# so the shared gen/go, pkg/auth and pkg/telemetry modules are available alongside services/feed-service.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETARCH
WORKDIR /src
COPY gen/go/go.mod gen/go/go.sum ./gen/go/
COPY pkg/auth/go.mod pkg/auth/go.sum ./pkg/auth/
COPY pkg/telemetry/go.mod pkg/telemetry/go.sum ./pkg/telemetry/
COPY services/feed-service/go.mod services/feed-service/go.sum ./services/feed-service/
WORKDIR /src/services/feed-service
RUN go mod download
WORKDIR /src
COPY gen/go ./gen/go
COPY pkg/auth ./pkg/auth
COPY pkg/telemetry ./pkg/telemetry
COPY services/feed-service ./services/feed-service
WORKDIR /src/services/feed-service
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/feed-service ./cmd/server

# Stage 2: ship only the binary on a minimal, shell-less, non-root base.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/feed-service /feed-service
# Numeric UID (distroless "nonroot") so Kubernetes runAsNonRoot can verify it is not root.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/feed-service"]
