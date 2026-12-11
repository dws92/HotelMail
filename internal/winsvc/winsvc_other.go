//go:build !windows

package winsvc

import (
	"context"
	"errors"
)

var errNotWindows = errors.New("den Windows-Dienst gibt es nur unter Windows – unter Linux bitte deploy/hotelmail.service (systemd) verwenden")

func IsService() bool { return false }

func Query() Status { return Status{} }

func Run(func(stop <-chan struct{}) int) error { return errNotWindows }

func Install(InstallOptions) error { return errNotWindows }

func Remove(string) error { return errNotWindows }

// RequestInstall startet den Hilfsprozess mit Administratorrechten.
func RequestInstall(context.Context, InstallOptions) error { return errNotWindows }
