# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY backend/ ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/workorders-api .

FROM gcr.io/distroless/static-debian12:nonroot AS prod
COPY --from=build /out/workorders-api /usr/local/bin/workorders-api
EXPOSE 4000
ENTRYPOINT ["/usr/local/bin/workorders-api"]
