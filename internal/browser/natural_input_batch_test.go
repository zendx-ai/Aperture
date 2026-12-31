package browser

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestNaturalInputBatchInterpolationAndFallback(t *testing.T) {
	samples := buildInterpolatedPointerBatch(point{x: 10, y: 20}, point{x: 40, y: 50}, 10000, 3)
	if len(samples) != 3 {
		t.Fatalf("expected 3 samples, got %d", len(samples))
	}
	for i := 1; i < len(samples); i++ {
		if samples[i].Timestamp <= samples[i-1].Timestamp {
			t.Fatalf("timestamps must be strictly monotonic: %+v", samples)
		}
		if samples[i].X <= samples[i-1].X || samples[i].Y <= samples[i-1].Y {
			t.Fatalf("coordinates must interpolate forward: %+v", samples)
		}
	}
	if samples[2].X != 40 || samples[2].Y != 50 {
		t.Fatalf("final sample must match target, got %+v", samples[2])
	}

	raw, err := json.Marshal(struct {
		Samples []pointerSample `json:"samples"`
	}{Samples: samples})
	if err != nil || len(raw) == 0 {
		t.Fatalf("marshal failed: err=%v", err)
	}

	owner := &running{}
	fallbackCalls := 0
	err = dispatchMouseMoveBatchVia(context.Background(),
		func(context.Context, any) error {
			return errors.New("{-32601 'Input.dispatchMouseMoveBatch' wasn't found}")
		},
		owner,
		samples,
		func(s pointerSample) error {
			fallbackCalls++
			if s.X != 40 || s.Y != 50 {
				t.Fatalf("fallback received wrong final point: %+v", s)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("unsupported batch method should fall back cleanly, got %v", err)
	}
	if fallbackCalls != 1 || !owner.inputBatchUnsupported.Load() {
		t.Fatalf("expected one fallback call and sticky unsupported flag, got calls=%d flag=%v", fallbackCalls, owner.inputBatchUnsupported.Load())
	}

	// Non-method-not-found errors must surface without masking.
	owner2 := &running{}
	err = dispatchMouseMoveBatchVia(context.Background(),
		func(context.Context, any) error { return errors.New("session closed") },
		owner2,
		samples,
		func(pointerSample) error {
			t.Fatal("must not fall back on unrelated transport error")
			return nil
		},
	)
	if err == nil || owner2.inputBatchUnsupported.Load() {
		t.Fatalf("expected propagated error without setting unsupported flag, got err=%v flag=%v", err, owner2.inputBatchUnsupported.Load())
	}
}
