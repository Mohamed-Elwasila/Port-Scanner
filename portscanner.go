package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const banner = `
 ____            _     ____
|  _ \ ___  _ __| |_  / ___|  ___ __ _ _ __  _ __   ___ _ __
| |_) / _ \| '__| __| \___ \ / __/ _' | '_ \| '_ \ / _ \ '__|
|  __/ (_) | |  | |_   ___) | (_| (_| | | | | | | |  __/ |
|_|   \___/|_|   \__| |____/ \___\__,_|_| |_|_| |_|\___|_|

                    [ TCP Port Scanner ]
`

// how long to wait for a service to send its greeting after connecting
const bannerTimeout = 1 * time.Second

// max length of a banner shown in the results
const maxBannerLen = 60

// well-known TCP ports and the service usually running on them
var commonServices = map[int]string{
	20:    "ftp-data",
	21:    "ftp",
	22:    "ssh",
	23:    "telnet",
	25:    "smtp",
	53:    "dns",
	67:    "dhcp",
	69:    "tftp",
	80:    "http",
	110:   "pop3",
	111:   "rpcbind",
	123:   "ntp",
	135:   "msrpc",
	137:   "netbios-ns",
	139:   "netbios-ssn",
	143:   "imap",
	161:   "snmp",
	389:   "ldap",
	443:   "https",
	445:   "smb",
	465:   "smtps",
	514:   "syslog",
	587:   "submission",
	631:   "ipp",
	636:   "ldaps",
	873:   "rsync",
	993:   "imaps",
	995:   "pop3s",
	1433:  "mssql",
	1521:  "oracle",
	1883:  "mqtt",
	2049:  "nfs",
	2375:  "docker",
	3000:  "dev-http",
	3306:  "mysql",
	3389:  "rdp",
	5000:  "upnp",
	5432:  "postgresql",
	5672:  "amqp",
	5900:  "vnc",
	6379:  "redis",
	6443:  "kubernetes",
	8000:  "http-alt",
	8080:  "http-proxy",
	8443:  "https-alt",
	9000:  "http-alt",
	9092:  "kafka",
	9200:  "elasticsearch",
	11211: "memcached",
	27017: "mongodb",
}

const maxPort = 65535

// scanResult describes an open port found by a worker
type scanResult struct {
	port   int
	banner string
}

// config holds the scan settings, from flags or from the prompts
type config struct {
	host    string
	ports   []int
	timeout time.Duration
	workers int
}

// parsePorts turns a list such as "22,80,8000-8100" into sorted, unique ports
func parsePorts(spec string) ([]int, error) {
	seen := make(map[int]bool)
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		first, last, isRange := strings.Cut(part, "-")
		if part == "" || (isRange && (first == "" || last == "")) {
			return nil, fmt.Errorf("invalid ports %q: use a list such as 22,80,8000-8100", spec)
		}
		from, err := parsePort(first)
		if err != nil {
			return nil, err
		}
		to := from
		if isRange {
			if to, err = parsePort(last); err != nil {
				return nil, err
			}
		}
		if to < from {
			return nil, fmt.Errorf("port range %q is backwards", part)
		}
		for port := from; port <= to; port++ {
			seen[port] = true
		}
	}
	ports := make([]int, 0, len(seen))
	for port := range seen {
		ports = append(ports, port)
	}
	sort.Ints(ports)
	return ports, nil
}

func parsePort(text string) (int, error) {
	port, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || port < 1 || port > maxPort {
		return 0, fmt.Errorf("invalid port %q: use a number from 1 to %d", text, maxPort)
	}
	return port, nil
}

// serviceName returns the common service for a port, or "unknown"
func serviceName(port int) string {
	if name, ok := commonServices[port]; ok {
		return name
	}
	return "unknown"
}

// cleanBanner keeps the first line of a service greeting, drops
// non-printable characters and truncates it so it fits on one line
func cleanBanner(raw []byte) string {
	line := string(raw)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	line = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, line)
	line = strings.TrimSpace(line)
	if len(line) > maxBannerLen {
		cut := maxBannerLen
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut-- // do not cut a multi-byte character in half
		}
		line = line[:cut] + "..."
	}
	return line
}

// scanPort tries to connect to host:port. If the port is open it waits
// briefly for the service to send a greeting (e.g. SSH, FTP, SMTP) and
// returns it as the banner. Services that wait for the client to speak
// first (e.g. HTTP) return an empty banner.
func scanPort(hostName string, port int, timeout time.Duration) (open bool, bannerText string) {
	addr := net.JoinHostPort(hostName, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false, ""
	}
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(bannerTimeout))
	buf := make([]byte, 256)
	n, _ := conn.Read(buf)
	return true, cleanBanner(buf[:n])
}

func worker(ports <-chan int, results chan<- scanResult, hostName string, timeout time.Duration, wg *sync.WaitGroup, scanned *int64) {
	defer wg.Done()
	for port := range ports {
		if open, bannerText := scanPort(hostName, port, timeout); open {
			results <- scanResult{port: port, banner: bannerText}
		}
		atomic.AddInt64(scanned, 1)
	}
}

// scan checks every port in cfg and returns the open ones in order.
// Progress is written to progress, which may be io.Discard.
func scan(cfg config, progress io.Writer) []scanResult {
	workerCount := min(cfg.workers, len(cfg.ports))
	ports := make(chan int, 100)
	results := make(chan scanResult, workerCount)
	var wg sync.WaitGroup
	var scanned int64

	wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go worker(ports, results, cfg.host, cfg.timeout, &wg, &scanned)
	}

	// send ports to workers
	go func() {
		for _, port := range cfg.ports {
			ports <- port
		}
		close(ports) // signals that all the ports have been sent
	}()

	// close the results channel once every worker is done
	go func() {
		wg.Wait()
		close(results)
	}()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var open []scanResult
	for {
		select {
		case result, more := <-results:
			if !more {
				fmt.Fprintf(progress, "\rProgress: %d/%d ports scanned\n", len(cfg.ports), len(cfg.ports))
				sort.Slice(open, func(i, j int) bool { return open[i].port < open[j].port })
				return open
			}
			open = append(open, result)
		case <-ticker.C:
			fmt.Fprintf(progress, "\rProgress: %d/%d ports scanned", atomic.LoadInt64(&scanned), len(cfg.ports))
		}
	}
}

// parseFlags reads the command line. With no arguments it asks instead.
func parseFlags(args []string, in io.Reader, out, errOut io.Writer) (config, error) {
	cfg := config{}
	flags := flag.NewFlagSet("portscanner", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.StringVar(&cfg.host, "host", "", "host name or IP address to scan")
	portSpec := flags.String("ports", "1-1024", "ports to scan, e.g. 22,80,8000-8100")
	flags.DurationVar(&cfg.timeout, "timeout", 400*time.Millisecond, "how long to wait for each connection")
	flags.IntVar(&cfg.workers, "workers", runtime.NumCPU()*20, "how many ports to check at once")
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}

	if len(args) == 0 {
		reader := bufio.NewReader(in)
		cfg.host = ask(reader, out, "Host: ")
		if answer := ask(reader, out, "Ports [1-1024]: "); answer != "" {
			*portSpec = answer
		}
	}

	switch {
	case flags.NArg() > 0:
		return cfg, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case strings.TrimSpace(cfg.host) == "":
		return cfg, errors.New("a host is required, e.g. -host localhost")
	case cfg.timeout <= 0:
		return cfg, errors.New("-timeout must be more than 0, e.g. 500ms")
	case cfg.workers < 1:
		return cfg, errors.New("-workers must be at least 1")
	}
	var err error
	cfg.ports, err = parsePorts(*portSpec)
	return cfg, err
}

func ask(reader *bufio.Reader, out io.Writer, question string) string {
	fmt.Fprint(out, question)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func printReport(out io.Writer, cfg config, open []scanResult) {
	fmt.Fprintf(out, "\nScanned %d port(s) on %s\n", len(cfg.ports), cfg.host)
	if len(open) == 0 {
		fmt.Fprintln(out, "No open ports found")
		return
	}
	fmt.Fprintf(out, "Found %d open port(s):\n\n", len(open))
	fmt.Fprintf(out, "  %-6s %-7s %-15s %s\n", "STATE", "PORT", "SERVICE", "BANNER")
	for _, r := range open {
		fmt.Fprintf(out, "  %-6s %-7d %-15s %s\n", "[OPEN]", r.port, serviceName(r.port), r.banner)
	}
}

// run is main without the exit, so tests can call it. It returns the exit
// code: 0 for a finished scan, 1 for a failed one, 2 for wrong arguments.
func run(args []string, in io.Reader, out, errOut io.Writer) int {
	cfg, err := parseFlags(args, in, out, errOut)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(errOut, "Error:", err)
		return 2
	}

	// Without this check, a typo in the name looks like "no open ports"
	if _, err := net.LookupHost(cfg.host); err != nil {
		fmt.Fprintf(errOut, "Error: cannot find host %q\n", cfg.host)
		return 1
	}

	fmt.Fprint(errOut, banner+"\n")
	printReport(out, cfg, scan(cfg, errOut))
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
