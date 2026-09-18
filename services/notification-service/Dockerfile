FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY internal/go internal/go
COPY schemas schemas
COPY services/notification-service/go.mod services/notification-service/go.sum services/notification-service/
RUN mkdir -p /src/internal/go/pkg/avro/schemas && cp /src/schemas/*.avsc /src/internal/go/pkg/avro/schemas/
WORKDIR /src/services/notification-service
RUN go mod download
COPY services/notification-service .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd

FROM alpine:3.20
RUN adduser -D -u 10001 app
COPY --from=builder /out/server /usr/local/bin/server
USER app
EXPOSE 8080
ENTRYPOINT ["server"]
