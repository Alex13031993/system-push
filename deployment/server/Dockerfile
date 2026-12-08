# syntax=docker/dockerfile:1.7

FROM golang:1.25-bookworm AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/push-api \
    ./cmd/api

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/push-outbox \
    ./cmd/outbox

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/push-device-admin \
    ./cmd/device-admin

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system push \
    && useradd --system --gid push --home-dir /nonexistent --shell /usr/sbin/nologin push

COPY --from=build /out/push-api /usr/local/bin/push-api
COPY --from=build /out/push-outbox /usr/local/bin/push-outbox
COPY --from=build /out/push-device-admin /usr/local/bin/push-device-admin

USER push:push
WORKDIR /app

ENTRYPOINT []
CMD ["/usr/local/bin/push-api"]
