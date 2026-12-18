package usecase

import (
	"context"
	"testing"
)

// The standalone constructor supports legacy keys. Registry entries always
// provide a device namespace, including the default OLT.
func TestCacheKeyNamespacing(t *testing.T) {
	def := &onuUsecase{oltID: ""}
	if got := def.cacheKey("board_1_pon_1"); got != "board_1_pon_1" {
		t.Errorf("standalone constructor must not prefix: got %q", got)
	}

	ns := &onuUsecase{oltID: "c300a"}
	if got := ns.cacheKey("board_3_pon_1"); got != "olt_c300a_board_3_pon_1" {
		t.Errorf("namespaced key = %q, want olt_c300a_board_3_pon_1", got)
	}
}

func TestWithNoCache(t *testing.T) {
	ctx := context.Background()
	if NoCacheFromContext(ctx) {
		t.Error("plain context must not be no-cache")
	}
	if !NoCacheFromContext(WithNoCache(ctx)) {
		t.Error("WithNoCache context must report no-cache")
	}
}
