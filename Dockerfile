FROM golang:alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -o /out/gondolier-operator ./cmd/operator

FROM alpine:3.23
RUN apk upgrade --no-cache \
    && apk add --no-cache ca-certificates \
    && adduser -D -u 1000 operator
COPY --from=builder /out/gondolier-operator /usr/local/bin/gondolier-operator
USER 1000:1000
EXPOSE 8081
ENTRYPOINT ["gondolier-operator"]
