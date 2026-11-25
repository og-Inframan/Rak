# syntax=docker/dockerfile:1
# The app's frontend: built and tested with Node, served by nginx, which
# proxies /api/ to the api at API_URL (filled in as the container starts).
# The build's context is frontend/.

FROM node:22-alpine AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm test && npm run build

# Alpine's package index, the cache key of the runtime stage's upgrade: a build
# cache keys a RUN on its command and base image alone, so without it an
# upgrade made before Alpine's latest fix would be served from the cache for
# good.
FROM scratch AS alpine-index
ADD https://dl-cdn.alpinelinux.org/alpine/latest-stable/main/x86_64/APKINDEX.tar.gz /main

# nginx's own unprivileged image: it runs as nginx (uid 101), listens on 8080,
# and its entrypoint can still fill the template, since it owns conf.d.
FROM nginxinc/nginx-unprivileged:1.30.6-alpine@sha256:f5116ed4606f3eb015dd4a8e28cb9b351476dc0ad4bc6e9f93b19cec130cdf03
# Alpine's security fixes, which reach its repositories before a new image of
# nginx's is published.
USER root
RUN --mount=from=alpine-index,target=/tmp/alpine-index apk upgrade --no-cache
USER 101
# Only API_URL is substituted into the template; nginx's own $variables stay.
ENV NGINX_ENVSUBST_FILTER=^API_URL$
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /src/dist /usr/share/nginx/html
EXPOSE 8080
