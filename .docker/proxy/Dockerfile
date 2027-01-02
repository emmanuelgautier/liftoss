# The reverse proxy of docker-compose.yml. The configuration is copied into the
# image, so deploying needs no file mounted from the repository.
FROM caddy:2.11-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
COPY Caddyfile /etc/caddy/Caddyfile
