module github.com/theNeuralHorizon/leaselie/examples/redsync

go 1.26.1

replace github.com/theNeuralHorizon/leaselie => ../..

require (
	github.com/alicebob/miniredis/v2 v2.41.0
	github.com/go-redsync/redsync/v4 v4.18.2
	github.com/redis/go-redis/v9 v9.23.0
	github.com/theNeuralHorizon/leaselie v0.0.0-00010101000000-000000000000
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/yuin/gopher-lua v1.1.1 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)
