FROM docker.io/library/node:26.7.0-bookworm-slim@sha256:4db36457f406501e6f608802e5da617e5fbd0e80b75901b6a09de1ae5a667d32 AS build
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
# Versão publicada: aparece como browser.release nos erros do navegador.
ARG APP_VERSION=dev
ENV VITE_APP_VERSION=$APP_VERSION
RUN npm exec --no -- tsc --noEmit && npm exec --no -- vite build

FROM docker.io/library/nginx:1.30.0-alpine@sha256:0272e4604ed93c1792f03695a033a6e8546840f86e0de20a884bb17d2c924883
COPY deploy/nginx.conf /etc/nginx/nginx.conf
COPY deploy/web-entrypoint.sh /web-entrypoint.sh
COPY --from=build /src/web/dist /usr/share/nginx/html
EXPOSE 8443
STOPSIGNAL SIGQUIT
ENTRYPOINT ["sh", "/web-entrypoint.sh"]
