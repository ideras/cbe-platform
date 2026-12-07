//go:build !linux

package sysvolume

import (
	"context"
	"errors"
)

var errWatchUnsupported = errors.New("this platform has no volume change notification")

// Watch has no change notification on this platform: the caller keeps polling.
func (System) Watch(context.Context, func()) error { return errWatchUnsupported }
