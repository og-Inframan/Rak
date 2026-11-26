# syntax=docker/dockerfile:1
# The app as one server, once a step needs one: the frontend built and
# tested with Node, then the backend built with Go, the frontend's build
# embedded in it (backend/internal/web), run from distroless (no shell, no
# package manager) as a user that is not root. It serves /api/, the pages
# and /healthz on port 8080. The build's context is the repository's root.
# While the app is the frontend alone, frontend/Dockerfile builds it instead.

FROM node:22-alpine AS frontend
WORKDIR /src
# The packages first, so a change to the code alone installs nothing.
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm test && npm run build

FROM golang:1.26.11-alpine AS backend
WORKDIR /src
# The modules first, so a change to the code alone downloads nothing.
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /src/dist ./internal/web/site
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/app .

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=backend /out/app /app
# Numeric, so a pod's runAsNonRoot can tell.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app"]
