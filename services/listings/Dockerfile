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
 && CGO_ENABLED=0 go build -o /out/seedtaxonomy ./scripts/seedtaxonomy

FROM alpine:3.20 AS server
RUN adduser -D -u 10001 app
COPY --from=builder /out/server /usr/local/bin/server
USER app
EXPOSE 8080
ENTRYPOINT ["server"]

FROM alpine:3.20 AS seedtaxonomy
COPY --from=builder /out/seedtaxonomy /usr/local/bin/seedtaxonomy
COPY schemas/category_attributes.json /schemas/category_attributes.json
COPY schemas/locations.json /schemas/locations.json
ENTRYPOINT ["/usr/local/bin/seedtaxonomy"]
