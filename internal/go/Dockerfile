# The migrate one-shot: the only thing that changes a schema.
#
# It is built from the shared module (internal/go/cmd/migrate, where goose
# lives) and carries every service's migrations on disk, so one container can
# bring every database up to date and exit. It deliberately does NOT copy
# schemas/: the avro package is the only thing that needs them and this binary
# does not import it.
FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY internal/go internal/go
WORKDIR /src/internal/go
RUN go mod download
RUN CGO_ENABLED=0 go build -o /out/migrate ./cmd/migrate

FROM alpine:3.20 AS migrate
COPY --from=builder /out/migrate /usr/local/bin/migrate
COPY services/auth-service/migrations         /migrations/auth-service
COPY services/listings/migrations             /migrations/listings
COPY services/search-service/migrations       /migrations/search-service
COPY services/media-service/migrations        /migrations/media-service
COPY services/messaging-service/migrations    /migrations/messaging-service
COPY services/trust-service/migrations        /migrations/trust-service
COPY services/notification-service/migrations /migrations/notification-service
ENTRYPOINT ["/usr/local/bin/migrate"]
