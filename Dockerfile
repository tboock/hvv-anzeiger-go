# One static binary, no shell, no package manager.
#
# The image names are fully qualified so that engines without a default
# registry, such as Podman, need not ask where to pull from.
FROM docker.io/library/golang:1.27.4 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hvv-anzeiger ./cmd/hvv-anzeiger

FROM scratch
# Geofox is reached over HTTPS; time zone data is embedded in the binary.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/hvv-anzeiger /hvv-anzeiger
USER 10001:10001
EXPOSE 8080
ENV HVV_CONFIG=/data/config.json \
    HVV_GEOFOX_RATE_LIMIT_FILE=/data/geofox-rate-limit.json \
    HVV_CREDENTIALS_FILE=/data/credentials.env \
    HVV_STATION_CACHE=/data/stations.json \
    HVV_DEPARTURE_CACHE=/data/departures.json \
    HVV_WEB_ENV_FILE=/data/web.env \
    HVV_WEB_HOST=0.0.0.0
ENTRYPOINT ["/hvv-anzeiger"]
CMD ["serve"]
