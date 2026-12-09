# ==============================================================================
# Stage 1: Pure Go static build (CGO_ENABLED=0, embedded web assets)
# ==============================================================================
FROM golang:1.23-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/softweb ./cmd/server

# ==============================================================================
# Stage 2: Minimal Alpine runtime (with git for Winget fallback & ca-certificates)
# ==============================================================================
FROM alpine:latest
WORKDIR /app

RUN apk add --no-cache git ca-certificates tzdata curl
ENV TZ=Asia/Shanghai

COPY --from=builder /bin/softweb /app/softweb
COPY config.yaml /app/config.default.yaml
COPY docker-entrypoint.sh /app/docker-entrypoint.sh
RUN chmod +x /app/softweb /app/docker-entrypoint.sh

EXPOSE 8080
ENTRYPOINT ["/app/docker-entrypoint.sh"]
CMD ["-config", "/app/config/config.yaml"]

