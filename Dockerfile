# syntax=docker/dockerfile:1

# Build selalu jalan di arsitektur host (BUILDPLATFORM) dan cross-compile ke target,
# jadi `docker buildx build --platform linux/amd64` dari Mac M-series tetap cepat.
FROM --platform=$BUILDPLATFORM golang:1.25-bookworm AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -e; \
    for bin in app migrate healthcheck; do \
      src=./$bin; [ "$bin" = app ] || src=./cmd/$bin; \
      CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
        go build -trimpath -ldflags="-s -w" -o /out/$bin $src; \
    done

# ---- runtime: distroless static (sudah ada CA cert & tzdata), tanpa shell, non-root.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /out/migrate /out/healthcheck /

# Public key JWT di-mount dari luar, jangan di-bake ke image:
#   -v ./keys/jwt_public.pem:/run/secrets/jwt_public.pem:ro
ENV JWT_PUBLIC_KEY_FILE=/run/secrets/jwt_public.pem
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/healthcheck"]

USER nonroot:nonroot
CMD ["/app"]
# Konfigurasi lewat environment (`--env-file .env`), bukan file .env di dalam image.
# Migrasi (sekali per rilis, bukan tiap start):
#   docker run --rm --env-file .env <image> /migrate up
