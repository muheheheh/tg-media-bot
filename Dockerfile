# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/tg-media-bot ./cmd/tg-media-bot

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 botuser

WORKDIR /app
COPY --from=builder /out/tg-media-bot /app/tg-media-bot
RUN mkdir -p /app/data && chown -R botuser:botuser /app

USER botuser
VOLUME ["/app/data"]

ENTRYPOINT ["/app/tg-media-bot"]
CMD ["-config", "/app/config.toml"]
