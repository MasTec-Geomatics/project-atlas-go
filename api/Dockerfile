FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY api/go.mod api/go.sum ./
RUN go mod download
COPY api/cmd ./cmd
COPY api/internal ./internal
ARG ATLAS_VERSION=0.1.0
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${ATLAS_VERSION}" -o /out/atlas-api ./cmd/atlas-api

FROM build AS worker-build
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${ATLAS_VERSION}" -o /out/atlas-worker ./cmd/atlas-worker

FROM build AS iam-worker-build
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${ATLAS_VERSION}" -o /out/atlas-iam-worker ./cmd/atlas-iam-worker

FROM build AS migration-build
RUN CGO_ENABLED=0 go build -trimpath -o /out/atlas-migrate ./cmd/atlas-migrate && \
    CGO_ENABLED=0 go build -trimpath -o /out/atlas-catalog-import ./cmd/atlas-catalog-import

FROM alpine:3.23 AS runtime
RUN apk add --no-cache ca-certificates
USER 65532:65532
FROM runtime AS migration
COPY --from=migration-build /out/atlas-migrate /out/atlas-catalog-import /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/atlas-migrate"]

FROM alpine:3.23 AS worker
RUN apk add --no-cache ca-certificates gdal-tools && install -d -o 65532 -g 65532 /var/lib/atlas-artifacts
USER 65532:65532
COPY --from=worker-build /out/atlas-worker /usr/local/bin/atlas-worker
ENTRYPOINT ["/usr/local/bin/atlas-worker"]

FROM runtime AS iam-worker
COPY --from=iam-worker-build /out/atlas-iam-worker /usr/local/bin/atlas-iam-worker
ENTRYPOINT ["/usr/local/bin/atlas-iam-worker"]

FROM runtime AS api
COPY --from=build /out/atlas-api /usr/local/bin/atlas-api
ENTRYPOINT ["/usr/local/bin/atlas-api"]
