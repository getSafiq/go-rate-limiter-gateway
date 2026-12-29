FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gateway ./cmd/gateway

FROM alpine:3.21
RUN adduser -D -u 10001 appuser
WORKDIR /app
COPY --from=builder /out/gateway /usr/local/bin/gateway
COPY configs/routes.example.yaml /app/routes.yaml
USER appuser
EXPOSE 8080
ENTRYPOINT ["gateway"]
CMD ["-config", "/app/routes.yaml"]
