# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/aetherflow ./cmd/aetherflow

FROM scratch

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/aetherflow /aetherflow
USER 65532:65532
ENV AETHERFLOW_ADDRESS=0.0.0.0:8080
EXPOSE 8080
ENTRYPOINT ["/aetherflow"]
