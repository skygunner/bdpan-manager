package engine

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitForConnection(t *testing.T) {
	attempts := 0
	err := waitForConnection(context.Background(), time.Millisecond, func(context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("network unavailable")
		}
		return nil
	})
	if err != nil || attempts != 3 {
		t.Fatalf("got error %v after %d attempts", err, attempts)
	}
}

func TestWaitForConnectionTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	err := waitForConnection(ctx, time.Second, func(context.Context) error {
		return errors.New("network unavailable")
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded", err)
	}
}
