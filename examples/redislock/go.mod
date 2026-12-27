module github.com/theNeuralHorizon/leaselie/examples/redislock

go 1.26.1

replace github.com/theNeuralHorizon/leaselie => ../..

require (
	github.com/alicebob/miniredis/v2 v2.41.0
	github.com/bsm/redislock v0.10.0
	github.com/redis/go-redis/v9 v9.19.0
	github.com/theNeuralHorizon/leaselie v0.0.0-00010101000000-000000000000
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/yuin/gopher-lua v1.1.1 // indirect
	go.uber.org/atomic v1.11.0 // indirect
)
