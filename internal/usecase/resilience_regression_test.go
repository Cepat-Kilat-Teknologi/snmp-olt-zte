package usecase

import (
	"context"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type auditCounter struct {
	*stubDriver
	entered, release chan struct{}
}

func (d *auditCounter) FetchBoardPonONUs(ctx context.Context, b, p int) ([]model.ONUInfoPerBoard, error) {
	d.entered <- struct{}{}
	<-d.release
	return []model.ONUInfoPerBoard{{ID: 1}}, nil
}
func TestAuditRedisDown(t *testing.T) {
	for _, down := range []bool{false, true} {
		mr := miniredis.RunT(t)
		if down {
			mr.SetError("ERR backend unavailable")
		}
		rc := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
		d := &auditCounter{&stubDriver{maxOnu: 3}, make(chan struct{}, 8), make(chan struct{})}
		uc := &driverUsecase{drv: d, redisRepository: repository.NewOnuRedisRepo(rc), cfg: createTestConfig()}
		done := make(chan error, 8)
		for i := 0; i < 8; i++ {
			go func() { _, err := uc.GetByBoardIDAndPonID(t.Context(), 1, 1); done <- err }()
		}
		timer := time.NewTimer(350 * time.Millisecond)
		n := 0
	loop:
		for n < 8 {
			select {
			case <-d.entered:
				n++
			case <-timer.C:
				break loop
			}
		}
		close(d.release)
		for i := 0; i < 8; i++ {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		rc.Close()
		t.Logf("redis error=%v concurrent reads=8 blocked driver calls=%d", down, n)
		if n != 1 {
			t.Errorf("expected singleflight, got %d", n)
		}
	}
}
