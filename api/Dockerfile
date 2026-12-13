FROM golang:1.26-alpine AS build
WORKDIR /src
COPY api/go.mod api/go.sum ./
RUN go mod download
COPY api/cmd ./cmd
COPY api/internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/atlas-api ./cmd/atlas-api

FROM build AS migration-build
RUN CGO_ENABLED=0 go build -trimpath -o /out/atlas-migrate ./cmd/atlas-migrate && \
    CGO_ENABLED=0 go build -trimpath -o /out/atlas-catalog-import ./cmd/atlas-catalog-import

FROM alpine:3.23 AS runtime
RUN apk add --no-cache ca-certificates
USER 65532:65532
FROM runtime AS migration
COPY --from=migration-build /out/atlas-migrate /out/atlas-catalog-import /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/atlas-migrate"]

FROM runtime AS api
COPY --from=build /out/atlas-api /usr/local/bin/atlas-api
ENTRYPOINT ["/usr/local/bin/atlas-api"]
