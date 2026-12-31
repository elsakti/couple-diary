FROM golang:1.27-alpine AS build
RUN apk add --no-cache gcc musl-dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# CGO dipakai driver SQLite. Link statis supaya binary jalan di image kosong.
RUN CGO_ENABLED=1 go build -trimpath -tags "osusergo netgo sqlite_omit_load_extension" \
      -ldflags '-s -w -linkmode external -extldflags "-static"' -o /couple-diary . \
    && mkdir -p /empty/data /empty/tmp

FROM scratch
COPY --from=build /couple-diary /couple-diary
# Dibutuhkan untuk HTTPS keluar ke layanan push.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:65532 /empty/data /data
COPY --from=build --chown=65532:65532 /empty/tmp /tmp
USER 65532:65532
ENV DB_PATH=/data/diary.db
EXPOSE 7090
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/couple-diary", "healthcheck"]
ENTRYPOINT ["/couple-diary"]
