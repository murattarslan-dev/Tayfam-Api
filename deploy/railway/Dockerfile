# syntax=docker/dockerfile:1
# Bütün backend tek container'da (ADR-0054). Bağlam repo köküdür.
FROM golang:1.27-alpine AS build
ARG RAILWAY_GIT_COMMIT_SHA=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir /out && for s in gateway identity core chat tek; do \
      CGO_ENABLED=0 go build -trimpath \
        -ldflags "-s -w -X github.com/murattarslan-dev/tayfam-api/internal/platform/buildinfo.Version=${RAILWAY_GIT_COMMIT_SHA}" \
        -o "/out/$s" "./cmd/$s" || exit 1; \
    done

FROM cloudflare/cloudflared:2026.10.7 AS cloudflared

# Root ile başlar: tek, her servisi kendi kullanıcısıyla çalıştırır. Kabuk yok.
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/ /app/
COPY --from=cloudflared /usr/local/bin/cloudflared /app/cloudflared
COPY deploy/railway/prod.env /app/prod.env
ENTRYPOINT ["/app/tek"]
