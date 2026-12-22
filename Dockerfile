# syntax=docker/dockerfile:1

FROM golang:1.26.12-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

RUN GOWORK=off CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /out/zyg ./cmd/zyg

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && mkdir -p /tmp && chmod 1777 /tmp
COPY --from=builder /out/zyg /usr/local/bin/zyg

USER 65532:65532
ENTRYPOINT ["/usr/local/bin/zyg"]
