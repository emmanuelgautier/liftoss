# The reverse proxy of docker-compose.yml. The configuration is copied into the
# image, so deploying needs no file mounted from the repository.
FROM caddy:2.11-alpine
COPY Caddyfile /etc/caddy/Caddyfile
