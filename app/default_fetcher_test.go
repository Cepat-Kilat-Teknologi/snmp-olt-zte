package app

import (
	"context"
	"errors"
	"testing"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
)

func TestDefaultOLTFetcher_ForSource_UnmatchedSource(t *testing.T) {
	a := testOLTEntry("a", "10.0.0.1", 1, map[int]int{1: 4})
	b := testOLTEntry("b", "10.0.0.2", 1, map[int]int{1: 4})

	t.Run("several OLTs skip verification", func(t *testing.T) {
		f := defaultOLTFetcher{reg: testRegistry("a", a, b)}
		got := f.ForSource("10.9.9.9")
		_, err := got.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 1)
		var appErr *apperrors.AppError
		if err == nil || !errors.As(err, &appErr) || appErr.Type != apperrors.ErrorTypeConfig {
			t.Fatalf("want config error so the batcher does not retry, got %v", err)
		}
	})

	t.Run("single OLT keeps the default fallback", func(t *testing.T) {
		f := defaultOLTFetcher{reg: testRegistry("a", a)}
		if got := f.ForSource("10.9.9.9"); got != f {
			t.Fatal("single-OLT deployment must fall back to the default fetcher")
		}
	})
}

func TestUnknownSourceFetcher_AllMethodsReturnConfigError(t *testing.T) {
	f := unknownSourceFetcher{}
	ctx := context.Background()
	calls := map[string]func() error{
		"list": func() error {
			_, err := f.GetByBoardIDAndPonID(ctx, 1, 1)
			return err
		},
		"invalidate": func() error { return f.InvalidateONUCache(ctx, 1, 1, 1) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(); !errors.Is(err, errUnknownTrapSource) {
				t.Fatalf("got %v, want errUnknownTrapSource", err)
			}
		})
	}
}
