# Port Scanner

A concurrent TCP port scanner I built from scratch in Go to learn network programming and concurrency. It scans a host over a port range, identifies common services, and grabs service banners. It uses only the standard library.

## Features

- Concurrent scanning with a worker pool of goroutines
- Service detection for common ports (ssh, http, mysql, ...)
- Banner grabbing to show the software running on a port (e.g. `SSH-2.0-OpenSSH_9.6`)
- Port lists and ranges, checked before the scan starts
- Live progress indicator
- Unit tests, including tests against real local TCP servers

## How It Works

1. Ports are sent through a channel to a pool of worker goroutines.
2. Each worker attempts a TCP connection with a timeout. If the port is open, it waits briefly for the service's greeting (the banner).
3. Open ports are collected, sorted, and printed with their service name and banner.

A shared atomic counter tracks progress without locks, and a `sync.WaitGroup` signals when all workers have finished.

## Usage

Requires Go 1.25+.

```bash
git clone https://github.com/Mohamed-Elwasila/Port-Scanner.git
cd Port-Scanner
go build -o portscanner .
./portscanner -host 192.168.1.10 -ports 1-1025
```

```
Scanned 1025 port(s) on 192.168.1.10
Found 3 open port(s):

  STATE  PORT    SERVICE         BANNER
  [OPEN] 21      ftp             220 (vsFTPd 3.0.5)
  [OPEN] 22      ssh             SSH-2.0-OpenSSH_9.6
  [OPEN] 80      http
```

| Flag | Default | Meaning |
|---|---|---|
| `-host` | (required) | Host name or IP address |
| `-ports` | `1-1024` | Single ports, lists and ranges |
| `-timeout` | `400ms` | How long to wait for each connection |
| `-workers` | 20 per CPU | How many ports to check at once |

Run it with no flags and it asks for the host and ports instead.

Run the tests:

```bash
go test -v ./...
```

## Author

Built by **Mohamed Elwasila** ([GitHub](https://github.com/Mohamed-Elwasila)).

> Only scan hosts you own or have permission to test.
