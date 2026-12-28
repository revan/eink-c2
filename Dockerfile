# syntax=docker/dockerfile:1

# Build on the build machine's native platform and cross-compile, so a
# multi-arch build doesn't run the Go toolchain under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags='-s -w' -o /out/eink-c2 ./cmd/eink-c2

# distroless/static has CA certificates (for HTTPS fetches) and a nonroot
# user. Time zone data is embedded in the binary.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/eink-c2 /eink-c2
EXPOSE 8080
ENTRYPOINT ["/eink-c2"]
CMD ["-config", "/config/eink-c2.hujson"]
