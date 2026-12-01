# syntax=docker/dockerfile:1
#
# RAK's picture taker (shots/): a design's HTML in, a JPEG of its first screen
# out, from one headless Chromium. The build's context is shots/.
#
# The runtime is chromedp's headless-shell (Chromium built for headless use,
# on Debian), pinned by its Chromium version, with fonts for India's scripts
# (Noto's, Devanagari, Bengali, Tamil, Telugu and the rest among them) and
# colour emoji, so a design in Hindi is drawn in Hindi. It runs as a user that
# is not root; Chromium's own sandbox needs user namespaces a pod does not
# have, so it runs without it, a page's script off and its every request
# answered by the service's own fetcher (guard.go).

FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/shots .

FROM chromedp/headless-shell:159.0.8154.34
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates fonts-noto-core fonts-noto-color-emoji fontconfig \
 && apt-get upgrade -y \
 && rm -rf /var/lib/apt/lists/* \
 && fc-cache -f \
 && groupadd --system --gid 65532 shots \
 && useradd --system --uid 65532 --gid 65532 --home-dir /tmp --shell /usr/sbin/nologin shots
COPY --from=build /out/shots /usr/local/bin/shots
ENV SHOTS_CHROME=/headless-shell/headless-shell \
    PORT=8080 \
    HOME=/tmp
# Numeric, so a pod's runAsNonRoot can tell.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/shots"]
