# ==============================================================================
# Stage 1: Pure Go static cross-build (CGO_ENABLED=0, embedded web assets)
# ==============================================================================
FROM --platform=$BUILDPLATFORM golang:1.23-alpine@sha256:383395b794dffa5b53012a212365d40c8e37109a626ca30d6151c8348d380b5f AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /bin/softweb ./cmd/server

# ==============================================================================
# Stage 2: Minimal Alpine runtime (non-root user, git for Winget fallback)
# ==============================================================================
FROM alpine@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
WORKDIR /app

LABEL org.opencontainers.image.title="SoftWeb" \
      org.opencontainers.image.description="SoftWeb LAN Software Distribution Hub" \
      org.opencontainers.image.source="https://github.com/windtobeone/softweb"

RUN apk add --no-cache git ca-certificates tzdata curl \
    && addgroup -g 1000 -S softweb \
    && adduser -u 1000 -S -G softweb -h /app -s /sbin/nologin softweb \
    && mkdir -p /app/config /app/storage \
    && chown -R softweb:softweb /app

ENV TZ=Asia/Shanghai

COPY --from=builder --chown=softweb:softweb /bin/softweb /app/softweb
COPY --chown=softweb:softweb config.example.yaml /app/config.default.yaml
COPY --chown=softweb:softweb docker-entrypoint.sh /app/docker-entrypoint.sh
RUN chmod 0755 /app/softweb /app/docker-entrypoint.sh && chmod 0644 /app/config.default.yaml

USER softweb

EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/api/v1/health >/dev/null || exit 1

ENTRYPOINT ["/app/docker-entrypoint.sh"]
CMD ["-config", "/app/config/config.yaml"]
