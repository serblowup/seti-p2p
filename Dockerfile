FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/node ./cmd/node

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=builder /out/node /usr/local/bin/node
WORKDIR /app
ENTRYPOINT ["/usr/local/bin/node"]
