FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/push-api ./cmd/api
RUN CGO_ENABLED=0 go build -o /out/outbox-worker ./cmd/outbox
RUN CGO_ENABLED=0 go build -o /out/push-device-admin ./cmd/device-admin

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/push-api /push-api
COPY --from=build /out/outbox-worker /outbox-worker
COPY --from=build /out/push-device-admin /push-device-admin
EXPOSE 8080
ENTRYPOINT ["/push-api"]
