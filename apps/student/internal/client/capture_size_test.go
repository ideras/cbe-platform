package client

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

// A screenshot whose size no screen has is no proof that capture works: the login check and a retest refuse it. The largest
// accepted is 16384 pixels a side and 40 million in all.
func TestAScreenshotCheckOfNoPossibleSizeIsRefused(t *testing.T) {
	impossible := [][2]int{{0, 3}, {4, 0}, {-1, 3}, {16385, 10}, {10, 16385}, {8000, 5001}}
	for _, size := range impossible {
		f := newFixture(t)
		var failing atomic.Bool
		s := requiredCaptureClient(t, f, &failing, func(o *Options) {
			o.Screenshots.Test = func(context.Context) (CaptureTestResult, error) {
				return CaptureTestResult{Width: size[0], Height: size[1]}, nil
			}
		})
		if _, err := s.Login(t.Context(), f.server.URL, " 00123 ", f.pin); err == nil || !strings.Contains(err.Error(), "could not capture your screen") {
			t.Errorf("%dx%d: login = %v", size[0], size[1], err)
		}
		if n := loginRequests(f); n != 0 {
			t.Errorf("%dx%d: %d logins reached the server", size[0], size[1], n)
		}
	}
	for _, size := range [][2]int{{8000, 5000}, {16384, 2441}, {1, 1}} {
		f := newFixture(t)
		var failing atomic.Bool
		s := requiredCaptureClient(t, f, &failing, func(o *Options) {
			o.Screenshots.Test = func(context.Context) (CaptureTestResult, error) {
				return CaptureTestResult{Width: size[0], Height: size[1]}, nil
			}
		})
		if _, err := s.Login(t.Context(), f.server.URL, " 00123 ", f.pin); err != nil {
			t.Errorf("%dx%d: login = %v", size[0], size[1], err)
		}
	}
	// A retest during the exam: the failure blocks editing until a later retest succeeds.
	f := newFixture(t)
	var failing atomic.Bool
	var width atomic.Int64
	width.Store(4)
	s := requiredCaptureClient(t, f, &failing, func(o *Options) {
		o.Screenshots.Test = func(context.Context) (CaptureTestResult, error) {
			return CaptureTestResult{Width: int(width.Load()), Height: 3}, nil
		}
	})
	loginClient(t, s, f)
	settled := func(v View) bool { return v.Capture.PendingReports == 0 && !v.Capture.Testing }
	waitView(t, s, settled)
	width.Store(0)
	if _, err := s.TestScreenshot(t.Context()); err == nil || !strings.Contains(err.Error(), "Screenshot verification failed") {
		t.Fatalf("retest = %v", err)
	}
	waitView(t, s, func(v View) bool { return !v.Capture.Ready && v.Capture.Blocked && settled(v) })
	width.Store(4)
	verifyRequired(t, s)
}
