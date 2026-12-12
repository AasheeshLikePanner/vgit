FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/vgit ./cmd/vgit

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ffmpeg \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/vgit /usr/local/bin/vgit
COPY --from=caddy:2.11-alpine /usr/bin/caddy /usr/local/bin/caddy
COPY deploy/Caddyfile /etc/caddy/Caddyfile
COPY --chmod=755 deploy/serve-hosted.sh /usr/local/bin/vgit-serve-hosted
WORKDIR /project
ENTRYPOINT ["vgit"]
CMD ["serve", "-addr", "127.0.0.1:7878"]
