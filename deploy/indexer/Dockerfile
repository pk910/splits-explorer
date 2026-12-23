# Container image of splits-indexer. It ships the indexer only; the one-time
# dump tooling (splits-import) is not in it. Build from the repository root:
#
#   docker build -f deploy/indexer/Dockerfile --build-arg VERSION=$(git rev-parse --short HEAD) -t splits-indexer .
#
FROM golang:1.27 AS build
WORKDIR /src/indexer
COPY indexer/go.mod indexer/go.sum ./
RUN go mod download
COPY indexer/ ./
# The commit the image is built from; the indexer prints it when it starts.
ARG VERSION=unknown
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/splits-indexer ./cmd/splits-indexer

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/splits-indexer /usr/local/bin/splits-indexer
# The configuration is mounted at /etc/splits-indexer; the cache directory it
# names must be a writable volume. Secrets come from the env files the
# configuration points to (store.envFile, rpcEnvFile), never from the image.
ENTRYPOINT ["/usr/local/bin/splits-indexer"]
CMD ["run", "--config", "/etc/splits-indexer/config.yaml"]
