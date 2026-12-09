# Schlankes Image: statisches Programm ohne Betriebssystem-Ballast (~13 MB),
# läuft als unprivilegierter Benutzer.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /hotelmail ./cmd/hotelmail

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /hotelmail /hotelmail
ENV HM_DATA_DIR=/data HM_LISTEN=0.0.0.0:8080
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/hotelmail"]
CMD ["serve"]
