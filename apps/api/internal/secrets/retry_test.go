package secrets

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryOnKeyChange(t *testing.T) {
	other := errors.New("write failed")
	wrapped := fmt.Errorf("write attempt: %w", ErrKeyChanged)
	tests := []struct {
		name      string
		results   []error
		wantCalls int
		wantErr   error
	}{
		{"success returns immediately", []error{nil}, 1, nil},
		{"unrelated error returns immediately", []error{other}, 1, other},
		{"sentinel is retried", []error{ErrKeyChanged, nil}, 2, nil},
		{"wrapped sentinel is retried", []error{wrapped, nil}, 2, nil},
		{"unrelated error stops retries", []error{wrapped, other}, 2, other},
		{"persistent key changes exhaust the attempt limit", []error{ErrKeyChanged}, maxKeyAttempts, ErrKeyChanged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var attempts []time.Time
				start := time.Now()
				err := retryOnKeyChange(t.Context(), func() error {
					attempts = append(attempts, time.Now())
					if len(attempts) > tt.wantCalls {
						t.Fatalf("unexpected call %d", len(attempts))
					}
					return tt.results[min(len(attempts), len(tt.results))-1]
				})
				if len(attempts) != tt.wantCalls {
					t.Errorf("got %d calls, want %d", len(attempts), tt.wantCalls)
				}
				if tt.wantErr == ErrKeyChanged {
					if err == ErrKeyChanged || !errors.Is(err, ErrKeyChanged) {
						t.Errorf("got %v, want an error wrapping ErrKeyChanged", err)
					}
				} else if err != tt.wantErr {
					t.Errorf("got error %v, want %v", err, tt.wantErr)
				}
				for i := 1; i < len(attempts); i++ {
					if !attempts[i].After(attempts[i-1]) {
						t.Errorf("call %d did not wait before retrying", i+1)
					}
				}
				if elapsed := time.Since(start); len(attempts) > 0 &&
					(!attempts[0].Equal(start) || elapsed != attempts[len(attempts)-1].Sub(start)) {
					t.Error("waited before the first call or after the final call")
				}
				if elapsed := time.Since(start); elapsed >= 2*time.Second {
					t.Errorf("waited %v, want less than 2s", elapsed)
				}
			})
		})
	}
}

func TestRetryOnKeyChangeBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const runs = 128
		firstDelays := make(map[time.Duration]struct{})
		var firstTotal, lastTotal time.Duration
		for range runs {
			var delays []time.Duration
			var previous time.Time
			_ = retryOnKeyChange(t.Context(), func() error {
				now := time.Now()
				if !previous.IsZero() {
					delays = append(delays, now.Sub(previous))
				}
				previous = now
				if len(delays) >= maxKeyAttempts-1 {
					return nil
				}
				return ErrKeyChanged
			})
			if len(delays) != maxKeyAttempts-1 || len(delays) == 0 {
				t.Fatalf("got %d retry delays, want %d", len(delays), maxKeyAttempts-1)
			}
			firstDelays[delays[0]] = struct{}{}
			firstTotal += delays[0]
			lastTotal += delays[len(delays)-1]
		}
		if len(firstDelays) < 2 {
			t.Error("first retry delay did not vary across runs")
		}
		// Jitter can affect individual waits, so compare averages across runs.
		if maxKeyAttempts > 2 && lastTotal <= firstTotal {
			t.Errorf("average last delay %v did not grow beyond average first delay %v", lastTotal/runs, firstTotal/runs)
		}
	})
}

func TestRetryOnKeyChangeCancelsDuringWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls int
		done := make(chan error, 1)
		go func() {
			done <- retryOnKeyChange(ctx, func() error {
				calls++
				if calls > 1 {
					return nil
				}
				return ErrKeyChanged
			})
		}()

		// Wait for the retry to block without advancing the clock to its timer.
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("before cancelling: got %d calls, want 1", calls)
		}
		select {
		case err := <-done:
			t.Fatalf("returned before cancelling: %v", err)
		default:
		}

		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if err != context.Canceled {
				t.Errorf("got %v, want context.Canceled", err)
			}
		default:
			t.Error("retry did not wake up when the context was cancelled")
		}
		if calls != 1 {
			t.Errorf("after cancelling: got %d calls, want 1", calls)
		}
	})
}
