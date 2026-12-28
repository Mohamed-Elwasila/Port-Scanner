package main

import (
	"bufio"
	"encoding/json"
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
	"syscall"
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

var version = "dev"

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

type job struct {
	target target
	port   int
}

// scanResult describes an open port found by a worker
type scanResult struct {
	Port     int    `json:"port"`
	Service  string `json:"service"`
	Detected bool   `json:"detected"`
	Banner   string `json:"banner,omitempty"`

	target target
}

type hostReport struct {
	Host    string       `json:"host"`
	Address string       `json:"address"`
	Open    []scanResult `json:"open"`
}

type report struct {
	HostsScanned int          `json:"hosts_scanned"`
	PortsPerHost int          `json:"ports_per_host"`
	Duration     float64      `json:"duration_seconds"`
	Hosts        []hostReport `json:"hosts"`
}

type config struct {
	hosts   string
	targets []target
	ports   []int
	timeout time.Duration
	workers int
	rate    int // 0 = no limit
	json    bool
	version bool
}

// parsePorts reads "22,80,8000-8100"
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
			cut-- // keep characters whole
		}
		line = line[:cut] + "..."
	}
	return line
}

func scanPort(address string, port int, timeout time.Duration) (result scanResult, open bool) {
	dial := func() (net.Conn, error) {
		for {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(address, strconv.Itoa(port)), timeout)
			if !errors.Is(err, syscall.EMFILE) {
				return conn, err
			}
			// out of connections, try again
			time.Sleep(10 * time.Millisecond)
		}
	}

	conn, err := dial()
	if err != nil {
		return result, false
	}
	defer conn.Close()

	result = scanResult{Port: port, Detected: true}
	result.Service, result.Banner = detect(conn, port, dial)
	if result.Service == "" {
		result.Service, result.Detected = serviceName(port), false
	}
	return result, true
}

func worker(jobs <-chan job, results chan<- scanResult, timeout time.Duration, wg *sync.WaitGroup, scanned *int64) {
	defer wg.Done()
	for j := range jobs {
		if result, open := scanPort(j.target.address, j.port, timeout); open {
			result.target = j.target
			results <- result
		}
		atomic.AddInt64(scanned, 1)
	}
}

func sendJobs(cfg config, jobs chan<- job) {
	defer close(jobs)
	var interval time.Duration
	if cfg.rate > 0 {
		interval = time.Second / time.Duration(cfg.rate)
	}
	next := time.Now()
	for _, port := range cfg.ports {
		for _, t := range cfg.targets {
			if interval > 0 {
				time.Sleep(time.Until(next))
			}
			jobs <- job{target: t, port: port}
			next = later(next, time.Now()).Add(interval)
		}
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func scan(cfg config, progress io.Writer) []hostReport {
	total := len(cfg.targets) * len(cfg.ports)
	workerCount := min(cfg.workers, total)
	jobs := make(chan job) // unbuffered for the rate limit
	results := make(chan scanResult, workerCount)
	var wg sync.WaitGroup
	var scanned int64

	wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go worker(jobs, results, cfg.timeout, &wg, &scanned)
	}
	go sendJobs(cfg, jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	open := make(map[target][]scanResult)
	for {
		select {
		case result, more := <-results:
			if !more {
				fmt.Fprintf(progress, "\rProgress: %d/%d ports scanned\n", total, total)
				return groupByHost(cfg.targets, open)
			}
			open[result.target] = append(open[result.target], result)
		case <-ticker.C:
			fmt.Fprintf(progress, "\rProgress: %d/%d ports scanned", atomic.LoadInt64(&scanned), total)
		}
	}
}

func groupByHost(targets []target, open map[target][]scanResult) []hostReport {
	hosts := []hostReport{}
	for _, t := range targets {
		if ports := open[t]; len(ports) > 0 {
			sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
			hosts = append(hosts, hostReport{Host: t.name, Address: t.address, Open: ports})
		}
	}
	return hosts
}

func parseFlags(args []string, in io.Reader, out, errOut io.Writer) (config, error) {
	cfg := config{}
	flags := flag.NewFlagSet("portscanner", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.StringVar(&cfg.hosts, "host", "", "hosts to scan, e.g. localhost or 192.168.1.0/24,example.com")
	portSpec := flags.String("ports", "1-1024", "ports to scan, e.g. 22,80,8000-8100")
	flags.DurationVar(&cfg.timeout, "timeout", 400*time.Millisecond, "how long to wait for each connection")
	flags.IntVar(&cfg.workers, "workers", runtime.NumCPU()*20, "how many ports to check at once")
	flags.IntVar(&cfg.rate, "rate", 0, "most ports to check per second, 0 for no limit")
	flags.BoolVar(&cfg.version, "version", false, "print the version")
	flags.BoolVar(&cfg.json, "json", false, "print the results as JSON")
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if cfg.version {
		return cfg, nil
	}

	if len(args) == 0 {
		reader := bufio.NewReader(in)
		cfg.hosts = ask(reader, out, "Host: ")
		if answer := ask(reader, out, "Ports [1-1024]: "); answer != "" {
			*portSpec = answer
		}
	}

	switch {
	case flags.NArg() > 0:
		return cfg, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case strings.TrimSpace(cfg.hosts) == "":
		return cfg, errors.New("a host is required, e.g. -host localhost")
	case cfg.timeout <= 0:
		return cfg, errors.New("-timeout must be more than 0, e.g. 500ms")
	case cfg.workers < 1:
		return cfg, errors.New("-workers must be at least 1")
	case cfg.rate < 0:
		return cfg, errors.New("-rate cannot be negative")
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

func printReport(out io.Writer, r report) {
	fmt.Fprintf(out, "\nScanned %d host(s), %d port(s) each, in %.1fs\n", r.HostsScanned, r.PortsPerHost, r.Duration)
	if len(r.Hosts) == 0 {
		fmt.Fprintln(out, "No open ports found")
		return
	}
	guessed := false
	for _, host := range r.Hosts {
		name := host.Host
		if host.Address != name {
			name += " (" + host.Address + ")"
		}
		fmt.Fprintf(out, "\n%s: %d open port(s)\n", name, len(host.Open))
		fmt.Fprintf(out, "  %-7s %-15s %s\n", "PORT", "SERVICE", "BANNER")
		for _, result := range host.Open {
			service := result.Service
			if !result.Detected && service != "unknown" {
				service += "?"
				guessed = true
			}
			line := fmt.Sprintf("  %-7d %-15s %s", result.Port, service, result.Banner)
			fmt.Fprintln(out, strings.TrimRight(line, " "))
		}
	}
	if guessed {
		fmt.Fprintln(out, "\n? = guessed from the port number")
	}
}

// run returns the exit code
func run(args []string, in io.Reader, out, errOut io.Writer) int {
	cfg, err := parseFlags(args, in, out, errOut)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(errOut, "Error:", err)
		return 2
	}

	if cfg.version {
		fmt.Fprintln(out, "portscanner", version)
		return 0
	}

	cfg.targets, err = parseHosts(cfg.hosts)
	if err != nil {
		fmt.Fprintln(errOut, "Error:", err)
		return 1
	}

	if !cfg.json {
		fmt.Fprint(errOut, banner+"\n")
	}
	fmt.Fprintf(errOut, "Scanning %d host(s), %d port(s) each...\n", len(cfg.targets), len(cfg.ports))

	start := time.Now()
	hosts := scan(cfg, errOut)
	result := report{
		HostsScanned: len(cfg.targets),
		PortsPerHost: len(cfg.ports),
		Duration:     time.Since(start).Seconds(),
		Hosts:        hosts,
	}

	if cfg.json {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			fmt.Fprintln(errOut, "Error:", err)
			return 1
		}
		return 0
	}
	printReport(out, result)
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
