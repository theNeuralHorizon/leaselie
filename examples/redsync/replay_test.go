package statement

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redsync/redsync/v4"
	"github.com/go-redsync/redsync/v4/redis"
	"github.com/go-redsync/redsync/v4/redis/goredis/v9"
	goredislib "github.com/redis/go-redis/v9"
)

// memory is a Store that can be interrupted just after its first read.
type memory struct {
	values    map[string]string
	afterRead func()
}

func (m *memory) Read(key string) (string, error) {
	value := m.values[key]
	if interrupt := m.afterRead; interrupt != nil {
		m.afterRead = nil
		interrupt()
	}
	return value, nil
}

func (m *memory) Write(key, value string) error {
	m.values[key] = value
	return nil
}

// The fake in statement_test.go only imitates redsync's scripts. This runs them
// for real, in three in-process Redis servers, through the failure leaselie
// found.
func TestTheRealScriptsAgree(t *testing.T) {
	tests := []struct {
		name    string
		opts    []redsync.Option
		printed string
	}{
		{"default", nil, ""},
		{"WithSetNXOnExtend", []redsync.Option{redsync.WithSetNXOnExtend()}, "100 110"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var servers []*miniredis.Miniredis
			var pools []redis.Pool
			for range 3 {
				server := miniredis.RunT(t)
				client := goredislib.NewClient(&goredislib.Options{Addr: server.Addr()})
				t.Cleanup(func() { client.Close() })
				servers = append(servers, server)
				pools = append(pools, goredis.NewPool(client))
			}
			locks := redsync.New(pools...)
			opts := append([]redsync.Option{redsync.WithExpiry(expiry)}, tt.opts...)
			ctx := context.Background()

			db := &memory{values: map[string]string{"balance": "100"}}
			db.afterRead = func() {
				for _, server := range servers {
					server.FastForward(expiry)
				}
				if err := Deposit(ctx, locks.NewMutex("account", opts...), db); err != nil {
					t.Errorf("deposit: %v", err)
				}
			}
			err := Print(ctx, locks.NewMutex("account", opts...), db)

			if printed := db.values["statement"]; printed != tt.printed || (err == nil) != (tt.printed != "") {
				t.Fatalf("want %q printed, got %q, %v", tt.printed, printed, err)
			}
		})
	}
}
