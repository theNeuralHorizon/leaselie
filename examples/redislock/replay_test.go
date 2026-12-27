package deposit

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/bsm/redislock"
	"github.com/redis/go-redis/v9"
)

// memory is a Store that can be interrupted just before a write.
type memory struct {
	value       string
	version     uint64
	beforeWrite func()
}

func (m *memory) ReadVersion(string) (string, uint64) { return m.value, m.version }

func (m *memory) Write(_, value string) {
	if interrupt := m.beforeWrite; interrupt != nil {
		m.beforeWrite = nil
		interrupt()
	}
	m.value = value
	m.version++
}

func (m *memory) WriteIf(string, string, uint64) error { panic("not used") }

// The adapter in deposit_test.go only imitates redislock's scripts. This runs
// them for real, in an in-process Redis, through the failure leaselie found.
func TestTheFailureAlsoHappensWithTheRealScripts(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	ctx := context.Background()
	locks := redislock.New(client)

	db := &memory{value: "100"}
	var second error
	db.beforeWrite = func() {
		server.FastForward(ttl)
		second = Locked(ctx, locks, db)
	}
	first := Locked(ctx, locks, db)

	if first != nil || second != nil {
		t.Fatalf("want both to report success, got %v and %v", first, second)
	}
	if db.value != "110" {
		t.Fatalf("want one of the two deposits lost, got %s", db.value)
	}
}
