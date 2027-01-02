# ❌ make ci failed at cb60defe4c93

| | |
|-|-|
| Commit | [cb60defe4c93](https://github.com/panyam/servicekit/commit/cb60defe4c93cbf912e0c1cd0bcaaa81dc8f4c3c) |
| Branch | `master` |
| Machine | Srirams-MacBook-Pro |
| Finished | 2026-12-18 10:20 UTC |
| Took | 225s |

## Steps

| Step | Result | Details |
|-|-|-|
| versions | pass | 4s |
| go | FAIL | 220s |

## Last 50 lines of the log

~~~~text
2026/12/18 02:20:19 Starting LoadTestConn connection: 1itv7jvocc
2026/12/18 02:20:19 Starting LoadTestConn connection: rf6l1mu7tu
2026/12/18 02:20:19 Start Handling Conn with:  &{{0x102f8dc80 <nil> LoadTestConn  {{} {} 0} 0s <nil> { } {{0 0 <nil>} {{} {0 0}}  false false} <nil> {[] {} <nil>}} 0 {0 0 <nil>} {0 0 <nil>}}
2026/12/18 02:20:19 Start Handling Conn with:  &{{0x102f8dc80 <nil> LoadTestConn  {{} {} 0} 0s <nil> { } {{0 0 <nil>} {{} {0 0}}  false false} <nil> {[] {} <nil>}} 0 {0 0 <nil>} {0 0 <nil>}}
2026/12/18 02:20:19 Starting LoadTestConn connection: z27f0u832p
2026/12/18 02:20:19 Start Handling Conn with:  &{{0x102f8dc80 <nil> LoadTestConn  {{} {} 0} 0s <nil> { } {{0 0 <nil>} {{} {0 0}}  false false} <nil> {[] {} <nil>}} 0 {0 0 <nil>} {0 0 <nil>}}
2026/12/18 02:20:19 Starting LoadTestConn connection: nkiqsvq0wq
2026/12/18 02:20:19 Start Handling Conn with:  &{{0x102f8dc80 <nil> LoadTestConn  {{} {} 0} 0s <nil> { } {{0 0 <nil>} {{} {0 0}}  false false} <nil> {[] {} <nil>}} 0 {0 0 <nil>} {0 0 <nil>}}
2026/12/18 02:20:19 Starting LoadTestConn connection: am061d7edv
2026/12/18 02:20:19 Starting LoadTestConn connection: azntfajapt
2026/12/18 02:20:19 Starting LoadTestConn connection: 8uwr2nedj9
2026/12/18 02:20:19 Starting LoadTestConn connection: lczkbtv2r9
2026/12/18 02:20:19 Starting LoadTestConn connection: z24f35qx80
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: 9bt38ls8z9
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: azntfajapt
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: am061d7edv
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: 1itv7jvocc
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: 8uwr2nedj9
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: z27f0u832p
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: rf6l1mu7tu
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: nkiqsvq0wq
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: lczkbtv2r9
    wsextra_test.go:867: Load test completed: 10 connections, 50 messages total, 0 errors
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed LoadTestConn connection: z24f35qx80
2026/12/18 02:20:19 Start Handling Conn with:  &{{0x102f8dc80 <nil> EchoConn  {{} {} 0} 0s <nil> { } {{0 0 <nil>} {{} {0 0}}  false false} <nil> {[] {} <nil>}} 0 {0 0 <nil>}}
2026/12/18 02:20:19 Starting EchoConn connection: 6n262xr3a9
    wsextra_test.go:926: Connection timeout test completed - connection remained stable during test period
2026/12/18 02:20:19 WebSocket Closed:  websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 Closed EchoConn connection: 6n262xr3a9
2026/12/18 02:20:19 Start Handling Conn with:  &{{0x102f8dc80 <nil> EchoConn  {{} {} 0} 0s <nil> { } {{0 0 <nil>} {{} {0 0}}  false false} <nil> {[] {} <nil>}} 0 {0 0 <nil>}}
2026/12/18 02:20:19 Starting EchoConn connection: k437442sky
2026/12/18 02:20:19 Closing due to Error:  invalid character 'i' looking for beginning of value
2026/12/18 02:20:19 Closed EchoConn connection: k437442sky
    wsextra_test.go:991: No response after invalid JSON (connection may be closed): websocket: close 1006 (abnormal closure): unexpected EOF
2026/12/18 02:20:19 SSEHub: closed all connections
FAIL
FAIL	github.com/panyam/servicekit/http	29.583s
go test failed in root
ci: go FAIL, 220s
make: *** [ci] Error 1
~~~~
