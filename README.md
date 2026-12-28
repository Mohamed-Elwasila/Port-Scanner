# Port Scanner

A TCP port scanner written in Go. I built it to learn networking and concurrency. It finds open ports and tries to work out what is running on them.

## Install

Download it for Linux from the [releases page](https://github.com/Mohamed-Elwasila/Port-Scanner/releases), or build it with Go 1.25+:

```bash
git clone https://github.com/Mohamed-Elwasila/Port-Scanner.git
cd Port-Scanner
go build -o portscanner .
```

## Usage

```bash
./portscanner -host localhost -ports 1-9000
```

```
localhost (127.0.0.1): 2 open port(s)
  PORT    SERVICE         BANNER
  631     https           CUPS/2.4 IPP/2.1
  5678    http
```

You can scan several hosts or a whole network:

```bash
./portscanner -host localhost,192.168.1.0/24 -ports 22,80,8000-8100
```

A `?` after a service means it was guessed from the port number.

Run `./portscanner -h` to see all the options, including JSON output and a rate limit.

## Tests

```bash
go test ./...
```
