FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -o /out/gondolier-operator ./cmd/operator

FROM alpine:3.21
RUN apk add --no-cache ca-certificates \
    && adduser -D -u 1000 operator
COPY --from=builder /out/gondolier-operator /usr/local/bin/gondolier-operator
USER 1000:1000
EXPOSE 8081
ENTRYPOINT ["gondolier-operator"]
