# Port Scanner

A concurrent TCP port scanner I built from scratch in Go to learn network programming and concurrency. It scans hosts or whole networks, works out which services are running, and grabs their banners. It uses only the standard library.

## Features

- Concurrent scanning with a worker pool of goroutines
- Scans several hosts or a network range such as `192.168.1.0/24`
- Optional rate limit, to go easy on a network
- Service detection from the replies: SSH, HTTP, HTTPS/TLS, FTP, SMTP, POP3, IMAP, VNC, MySQL, MariaDB and Redis
- Banner grabbing to show the software running on a port (e.g. `SSH-2.0-OpenSSH_9.6`)
- Port lists and ranges, checked before the scan starts
- JSON output for scripts
- Live progress indicator
- Unit tests, including tests against real local TCP servers

## How It Works

1. Every host and port pair is sent through a channel to a pool of worker goroutines, slowed down by `-rate` if it is set.
2. Each worker attempts a TCP connection with a timeout. If the port is open, it waits briefly for the service to speak first, as SSH and MySQL do.
3. If the service stays silent, the worker tries TLS, then a plain HTTP request. Ports 9100-9107 are skipped here, because printers print whatever they are sent.
4. If the replies do not identify the service, its name is guessed from the port number and marked with `?`.
5. Open ports are grouped by host, sorted and printed.

A shared atomic counter tracks progress without locks, and a `sync.WaitGroup` signals when all workers have finished.

## Install

On Linux, download the file for your computer from the [releases page](https://github.com/Mohamed-Elwasila/Port-Scanner/releases) (`amd64` for most PCs, `arm64` for a Raspberry Pi), then:

```bash
tar -xzf portscanner-linux-amd64.tar.gz
./portscanner -version
```

Or build it yourself, with Go 1.25+:

```bash
git clone https://github.com/Mohamed-Elwasila/Port-Scanner.git
cd Port-Scanner
go build -o portscanner .
```

## Usage

```bash
./portscanner -host 192.168.1.0/24,localhost -ports 22,80,8000-8100 -rate 500
./portscanner -host localhost -ports 1-9000
```

```
Scanned 1 host(s), 9000 port(s) each, in 1.0s

localhost (127.0.0.1): 2 open port(s)
  PORT    SERVICE         BANNER
  631     https           CUPS/2.4 IPP/2.1
  5678    http
```

| Flag | Default | Meaning |
|---|---|---|
| `-host` | (required) | Host names, IP addresses and network ranges, up to 65,536 hosts |
| `-ports` | `1-1024` | Single ports, lists and ranges |
| `-timeout` | `400ms` | How long to wait for each connection |
| `-workers` | 20 per CPU | How many ports to check at once |
| `-rate` | no limit | Most ports to check per second |
| `-version` | | Print the version |
| `-json` | off | Print the results as JSON |

Run it with no flags and it asks for the host and ports instead.

In JSON, `detected` is `false` when the service is only a guess from the port number.

Progress is written to the error stream, so JSON output can be piped:

```bash
./portscanner -host localhost -json | jq '.hosts[].open[].port'
```

The exit code is 0 when the scan finished, 1 when a host is invalid or cannot be found, and 2 for wrong arguments.

## Tests

```bash
go test -v ./...
```

## Releasing

Pushing a version tag makes GitHub build the Linux downloads:

```bash
git tag v1.0.0
git push origin v1.0.0
```

## Author

Built by **Mohamed Elwasila** ([GitHub](https://github.com/Mohamed-Elwasila)).
