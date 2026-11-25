# syntax=docker/dockerfile:1
# The app's backend: built with Go, run from distroless (no shell, no package
# manager), as a user that is not root. The build's context is backend/.

FROM golang:1.26.11-alpine AS build
WORKDIR /src
# The modules first, so a change to the code alone downloads nothing.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/app .

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/app /app
# Numeric, so a pod's runAsNonRoot can tell.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app"]
