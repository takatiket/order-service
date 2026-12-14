# Go Implementation Hexagonal Architecture

## how to install 
Clone this repository first, then
```
go mod tidy
```

## how to run 
```
go run app/main.go
```
## Docker

Image berisi tiga binary statis: `/app` (server, default), `/migrate`, `/healthcheck`.
Konfigurasi dibaca dari environment, bukan dari file `.env` di dalam image.

```bash
docker build -t order-service .
# dari Mac M-series untuk server x86:
docker buildx build --platform linux/amd64 -t order-service .

# migrasi, sekali per rilis (jalankan sebelum start versi baru)
docker run --rm --env-file .env order-service /migrate up

docker run -d --name order-service --env-file .env -p 8080:8080 \
  -v "$PWD/keys/jwt_public.pem:/run/secrets/jwt_public.pem:ro" order-service
```

- Di dalam container, `DB_HOST`, `REDIS_HOST`, dan `BACKOFFICE_BASE_URL` tidak boleh `localhost`; pakai nama host/service yang bisa dijangkau dari container.
- Public key JWT di-mount, tidak ikut image (`JWT_PUBLIC_KEY_FILE` default `/run/secrets/jwt_public.pem`).
- `HEALTHCHECK` memanggil `/health-check` lewat `/healthcheck` (image tanpa curl/shell).
