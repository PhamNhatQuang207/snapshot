FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETARCH
WORKDIR /src/lambdas/thumbnail
COPY lambdas/thumbnail/go.mod lambdas/thumbnail/go.sum ./
RUN go mod download
COPY lambdas/thumbnail ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/thumbnail-worker ./cmd/local

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/thumbnail-worker /thumbnail-worker
USER 65532:65532
ENTRYPOINT ["/thumbnail-worker"]
