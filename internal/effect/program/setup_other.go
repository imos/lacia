//go:build !windows

package program

import (
	"context"
	"errors"
)

func PowerShell() (Program, error) { return Program{}, errors.ErrUnsupported }

func windowsBrowser(context.Context, string) error { return errors.ErrUnsupported }
