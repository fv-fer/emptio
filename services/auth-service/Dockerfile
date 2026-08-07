FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY internal/go internal/go
COPY schemas schemas
COPY services/auth-service/go.mod services/auth-service/go.sum services/auth-service/
RUN mkdir -p /src/internal/go/pkg/avro/schemas && cp /src/schemas/*.avsc /src/internal/go/pkg/avro/schemas/
WORKDIR /src/services/auth-service
RUN go mod download
COPY services/auth-service .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd

FROM alpine:3.20
RUN adduser -D -u 10001 app
COPY --from=builder /out/server /usr/local/bin/server
USER app
EXPOSE 8080
ENTRYPOINT ["server"]
