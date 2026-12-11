// Package version enthält die Versionsnummer des Programms. Sie wird beim
// Bauen gesetzt:  go build -ldflags "-X hotelmail/internal/version.Version=v1.2.3"
// Eigene Builds ohne Versionsnummer heißen "dev" und aktualisieren sich nie selbst.
package version

var Version = "dev"
