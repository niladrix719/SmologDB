# Build on the builder's own chip and cross-compile, so arm64 needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o /smologdb ./cmd/smologdb

FROM alpine:3
LABEL org.opencontainers.image.source=https://github.com/niladrix719/SmologDB
COPY --from=build /smologdb /usr/local/bin/smologdb
ENTRYPOINT ["smologdb"]
