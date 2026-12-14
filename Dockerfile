FROM golang:1.21-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/tg-ops-commander ./cmd/tg-ops

FROM alpine:3.20
RUN apk add --no-cache ca-certificates docker-cli
COPY --from=builder /out/tg-ops-commander /usr/local/bin/tg-ops-commander
ENTRYPOINT ["/usr/local/bin/tg-ops-commander"]
