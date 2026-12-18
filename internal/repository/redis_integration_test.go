package repository

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Exercise the Lua scripts with a real, ephemeral Redis when installed.
// Use a short private path for the Unix socket on macOS. No TCP listener.
func TestRedisRevisionIntegration(t *testing.T) {
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server unavailable")
	}
	dir, err := os.MkdirTemp("/tmp", "olt-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "redis.sock")
	cmd := exec.CommandContext(t.Context(), binary, "--port", "0", "--unixsocket", socket, "--save", "", "--appendonly", "no", "--maxmemory-policy", "allkeys-lru")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	db := redis.NewClient(&redis.Options{Network: "unix", Addr: socket, MaxRetries: -1})
	defer db.Close()
	end := time.Now().Add(5 * time.Second)
	for db.Ping(t.Context()).Err() != nil {
		if time.Now().After(end) {
			t.Fatal("redis-server startup timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	checkLostRevision(t, db)
	r := &onuRedisRepo{db}
	old, _ := r.BeginPonRead(t.Context(), "lost")
	if err := r.ClearPon(t.Context(), "lost", []string{"snapshot", "serial"}); err != nil {
		t.Fatal(err)
	}
	if db.Exists(t.Context(), "snapshot").Val() != 0 || r.setCache(old, "snapshot", nil, 60) != ErrCacheSuperseded {
		t.Fatal("clear failed")
	}
}
