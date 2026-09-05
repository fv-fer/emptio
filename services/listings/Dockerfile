FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY internal/go internal/go
COPY schemas schemas
COPY services/listings/go.mod services/listings/go.sum services/listings/
RUN mkdir -p /src/internal/go/pkg/avro/schemas && cp /src/schemas/*.avsc /src/internal/go/pkg/avro/schemas/
WORKDIR /src/services/listings
RUN go mod download
COPY services/listings .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd \
 && CGO_ENABLED=0 go build -o /out/seed-taxonomy ./scripts/seed-taxonomy \
 && CGO_ENABLED=0 go build -o /out/seed-vehicles ./scripts/seed-vehicles

FROM alpine:3.20 AS server
RUN adduser -D -u 10001 app
COPY --from=builder /out/server /usr/local/bin/server
USER app
EXPOSE 8080
ENTRYPOINT ["server"]

# One-shot category/location seeder (make seed-taxonomy). The canonical seed
# files live under seed/ as AES-GCM ciphertext; the containers decrypt them
# with SEED_PASSPHRASE at run time.
FROM alpine:3.20 AS seed-taxonomy
COPY --from=builder /out/seed-taxonomy /usr/local/bin/seed-taxonomy
COPY seed /seed
ENTRYPOINT ["/usr/local/bin/seed-taxonomy"]

# One-shot catalog seeder (make seed-vehicles): manufacturers → models
# [→ engines] + category_manufacturers from seed/catalogs/<categoryId>/*.enc.
FROM alpine:3.20 AS seed-vehicles
COPY --from=builder /out/seed-vehicles /usr/local/bin/seed-vehicles
COPY seed /seed
ENTRYPOINT ["/usr/local/bin/seed-vehicles"]
