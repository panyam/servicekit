module github.com/panyam/servicekit/hybrid

go 1.26.0

toolchain go1.27.5

require (
	connectrpc.com/connect/v2 v2.0.2
	github.com/gorilla/websocket v1.5.4-0.20240701034025-d67f41855da4
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.32.0
	github.com/panyam/servicekit v0.2.11
	google.golang.org/genproto/googleapis/api v0.0.0-20261012220534-4341edf3f941
	google.golang.org/grpc v1.84.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/panyam/gocurrent v0.1.5 // indirect
	github.com/panyam/goutils v0.1.17 // indirect
	golang.org/x/net v0.61.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	golang.org/x/time v0.15.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261005182115-fad411399dd8 // indirect
)

replace github.com/panyam/servicekit => ..
