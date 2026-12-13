FROM golang:1.26-alpine AS build
WORKDIR /src
COPY api/go.mod api/go.sum ./
RUN go mod download
COPY api/cmd ./cmd
COPY api/internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/atlas-api ./cmd/atlas-api

FROM alpine:3.23
RUN apk add --no-cache ca-certificates
USER 65532:65532
COPY --from=build /out/atlas-api /usr/local/bin/atlas-api
ENTRYPOINT ["/usr/local/bin/atlas-api"]
