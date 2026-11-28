# syntax=docker/dockerfile:1
# rak-engine: the binary that runs a RAK app's whole backend from its
# app.yaml, with the admin's committed build (admin/dist) embedded, so no
# Node is needed. The build's context is engine/. Run from distroless (no
# shell, no package manager) as a user that is not root.
#
# An app's image is FROM this one, with its files where the defaults look:
#
#   FROM <this image>
#   COPY backend/app.yaml /app/app.yaml
#   COPY --from=frontend /src/dist /app/site
#   COPY backend/import.sql /app/import.sql   # only while the app moves over
#
# and the binary is /rak-engine, so another image may COPY --from= it. The
# default command is serve (the app); `rak-engine tools` is RAK's check,
# client and format server.

FROM golang:1.26.11-alpine AS build
WORKDIR /src
# The modules first, so a change to the code alone downloads nothing.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/rak-engine ./cmd/rak-engine

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/rak-engine /rak-engine
ENV ENGINE_APP=/app/app.yaml \
    ENGINE_FRONTEND_DIR=/app/site \
    ENGINE_IMPORT_SQL=/app/import.sql \
    PORT=8080
# Numeric, so a pod's runAsNonRoot can tell.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/rak-engine"]
CMD ["serve"]
