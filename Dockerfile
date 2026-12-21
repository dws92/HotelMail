# Schlankes Image: statisches Programm ohne Betriebssystem-Ballast (~13 MB),
# läuft als unprivilegierter Benutzer.
# Der Bau läuft immer auf der Plattform des Bau-Rechners; Go übersetzt direkt für
# das Ziel (amd64, arm64 …) – kein Emulator nötig.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X hotelmail/internal/version.Version=${VERSION}" -o /hotelmail ./cmd/hotelmail
# leerer Datenordner – im fertigen Image gehört er dem unprivilegierten Benutzer
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="HotelMail" \
      org.opencontainers.image.description="Browser-Mailprogramm (IMAP) für Hotels und Restaurants" \
      org.opencontainers.image.source="https://github.com/dws92/HotelMail" \
      org.opencontainers.image.licenses="GPL-3.0-or-later"
COPY --from=build /hotelmail /hotelmail
# 65532 = Benutzer „nonroot“ im distroless-Image; ein neues Docker-Volume übernimmt diese Rechte
COPY --from=build --chown=65532:65532 /out/data /data
COPY LICENSE COPYRIGHT internal/web/static/lizenzen.txt /usr/share/doc/hotelmail/
# Im Container wird das Image aktualisiert, nicht das Programm: Updates nur anzeigen.
# Updates wie beim Windows-Programm: der Starter (PID 1) startet die neueste
# heruntergeladene, signaturgeprüfte Version aus /data/updates – das Image selbst
# bleibt unverändert. Ein neueres Image hat immer Vorrang. Abschalten mit
# HM_SELF_UPDATE=0 (dann nur anzeigen).
ENV HM_DATA_DIR=/data HM_LISTEN=0.0.0.0:8080
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/hotelmail"]
CMD ["serve"]
