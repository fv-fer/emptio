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
 && CGO_ENABLED=0 go build -o /out/seed-vehicles ./scripts/seed-vehicles \
 && CGO_ENABLED=0 go build -o /out/republish ./scripts/republish \
 && CGO_ENABLED=0 go build -o /out/load-streets ./scripts/load-streets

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

# One-shot search-index refresh (make republish): re-emits listings.updated for
# every live listing so the index picks up freshly resolved pin coordinates
# (docs/plans/listing-pins.md). Idempotent — the consumer upserts.
FROM alpine:3.20 AS republish
COPY --from=builder /out/republish /usr/local/bin/republish
ENTRYPOINT ["/usr/local/bin/republish"]

# One-shot street-name loader (make load-streets): converges the streets table
# to the artifact `make maps-streets` builds from the OSM extract. The artifact
# is mounted read-only at /streets (maps/data is gitignored, so it is not baked
# into the image).
FROM alpine:3.20 AS load-streets
COPY --from=builder /out/load-streets /usr/local/bin/load-streets
ENTRYPOINT ["/usr/local/bin/load-streets"]
