FROM golang:1.26.1-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY pkg ./pkg
COPY proto ./proto
COPY services/bff-web ./services/bff-web

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/bff-web \
    ./services/bff-web/cmd/server

FROM alpine:3.23

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app
COPY --from=builder /out/bff-web /app/bff-web

USER 65532:65532
EXPOSE 8080

ENTRYPOINT ["/app/bff-web"]
