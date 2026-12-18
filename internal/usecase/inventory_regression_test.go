package usecase

import (
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestAuditOlderGET(t *testing.T) {
	mr := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer db.Close()
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rc.Close()
	d := &blockedInventory{&stubDriver{maxOnu: 3}, make(chan struct{}), make(chan struct{})}
	a := &driverUsecase{drv: d, redisRepository: repository.NewOnuRedisRepo(db), cfg: createTestConfig()}
	a.cfg.CacheCfg.EmptyOnuIDTTL = 60
	b := &driverUsecase{drv: &stubDriver{maxOnu: 3, occupiedIDs: []int{1, 2}}, redisRepository: repository.NewOnuRedisRepo(rc), cfg: a.cfg}
	done := make(chan error, 1)
	go func() { _, err := a.GetEmptyOnuID(t.Context(), 1, 1); done <- err }()
	select {
	case <-d.started:
	case <-time.After(2 * time.Second):
		t.Fatal("GET did not start")
	}
	if err := b.UpdateEmptyOnuID(t.Context(), 1, 1); err != nil {
		t.Fatal(err)
	}
	read := func() []int {
		ids, err := b.GetEmptyOnuID(t.Context(), 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		var result []int
		for _, id := range ids {
			result = append(result, id.ID)
		}
		return result
	}
	t.Logf("immediately after POST free=%v", read())
	close(d.resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if ids := read(); len(ids) != 1 || ids[0] != 3 {
		t.Errorf("after older GET finished free=%v want [3]", ids)
	}
}
