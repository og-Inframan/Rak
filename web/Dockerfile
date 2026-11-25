# RAK's web app: built and tested with Node, served by nginx, which proxies
# /api/ to RAK's api at API_URL (filled in as the container starts).

FROM node:22-alpine AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm test && npm run build

FROM nginx:1.27-alpine
# Only API_URL is substituted into the template; nginx's own $variables stay.
ENV NGINX_ENVSUBST_FILTER=^API_URL$
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /src/dist /usr/share/nginx/html
EXPOSE 8080
