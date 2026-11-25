# syntax=docker/dockerfile:1
#
# RAK's backend: one image, /app/api by default, and /app/mcp and /app/kit (RAK
# Kit, docs/plans/kit.md) beside it. The build's context is api/.
#
# The runtime is Alpine with a user of its own, not distroless: Inframan starts
# a service's start_command as /bin/sh -c "<command>" (the mcp service's is
# `exec /app/mcp`), and a distroless image has no /bin/sh (its debug image has
# /busybox/sh alone).

FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mcp ./cmd/mcp \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/kit ./cmd/kit

FROM alpine:3.22.8
# Alpine's fixes since its release; a user and group that are not root.
RUN apk upgrade --no-cache \
 && addgroup -S -g 65532 rak \
 && adduser -S -D -H -u 65532 -G rak -s /sbin/nologin rak
COPY --from=build /out/api /app/api
COPY --from=build /out/mcp /app/mcp
COPY --from=build /out/kit /app/kit
# Numeric, so a pod's runAsNonRoot can tell.
USER 65532:65532
EXPOSE 8080
CMD ["/app/api"]
