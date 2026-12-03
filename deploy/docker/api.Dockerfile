# syntax=docker/dockerfile:1

# MAR HTTP server image (cmd/api). The build is static
# (CGO_ENABLED=0) so it can run on a minimal base.

# --- build stage ---
FROM golang:1.27-alpine AS build

WORKDIR /src

# The module files are copied before the rest to take advantage of layer
# caching: changing the code does not invalidate the dependency download.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mar-api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mar-worker ./cmd/worker

# --- runtime stage ---
FROM alpine:3.22

RUN apk add --no-cache ca-certificates && \
    adduser -D -u 10001 mar

COPY --from=build /out/mar-api /out/mar-worker /usr/local/bin/

USER mar
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/mar-api"]
