# Copyright 2026 Scalytics, Inc.
# Copyright 2026 Mirko Kämpf
#
# Multi-stage build for KafGraph

# ─── Builder ─────────────────────────────────────────────────────────────────
# Runs on the build platform and cross-compiles for the target platform, so
# `docker buildx build --platform linux/amd64,linux/arm64` puts a binary of
# the matching architecture into each image.
FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS builder

RUN apk add --no-cache git ca-certificates

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG GIT_COMMIT=unknown
ARG BUILD_DATE=unknown
# Set by BuildKit from --platform (default: the platform of the builder).
ARG TARGETOS
ARG TARGETARCH

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -ldflags "-s -w \
        -X github.com/scalytics/kafgraph/internal/config.Version=${VERSION} \
        -X github.com/scalytics/kafgraph/internal/config.GitCommit=${GIT_COMMIT} \
        -X github.com/scalytics/kafgraph/internal/config.BuildDate=${BUILD_DATE}" \
    -o /app/kafgraph \
    ./cmd/kafgraph

# ─── Runtime ─────────────────────────────────────────────────────────────────
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata

RUN addgroup -S kafgraph && adduser -S kafgraph -G kafgraph

COPY --from=builder /app/kafgraph /usr/local/bin/kafgraph

RUN mkdir -p /var/lib/kafgraph && chown kafgraph:kafgraph /var/lib/kafgraph

USER kafgraph

EXPOSE 7474 7687 9090

ENV KAFGRAPH_DATA_DIR=/var/lib/kafgraph
ENV KAFGRAPH_HOST=0.0.0.0

ENTRYPOINT ["kafgraph"]
