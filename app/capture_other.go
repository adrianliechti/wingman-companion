//go:build !windows && (!darwin || !cgo)

package main

import (
	"context"
	"errors"
)

func captureRegion(context.Context) ([]byte, error) {
	return nil, errors.ErrUnsupported
}
