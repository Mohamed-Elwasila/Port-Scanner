package main

import (
	"bufio"
	"fmt"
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

// scanResult describes an open port found by a worker
type scanResult struct {
	port   int
	banner string
}

func printBanner() {
	fmt.Print(banner + "\n")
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

func main() {
	printBanner()

	workerCount := runtime.NumCPU() * 20
	ports := make(chan int, 100)
	results := make(chan scanResult, workerCount)
	var openPorts []scanResult
	var wg sync.WaitGroup
	var scanned int64

	reader := bufio.NewReader(os.Stdin)
	fmt.Print("Host: ")
	hostName, _ := reader.ReadString('\n')
	hostName = strings.TrimSpace(hostName)

	fmt.Print("First port: ")
	line, _ := reader.ReadString('\n')
	firstPort, _ := strconv.Atoi(strings.TrimSpace(line))

	fmt.Print("Last port: ")
	line, _ = reader.ReadString('\n')
	lastPort, _ := strconv.Atoi(strings.TrimSpace(line))
	if lastPort == 0 || lastPort < firstPort {
		lastPort = firstPort + 1024
	}

	totalPorts := lastPort - firstPort + 1
	fmt.Printf("\nScanning %s [ports %d-%d]...\n", hostName, firstPort, lastPort)

	wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go worker(ports, results, hostName, 400*time.Millisecond, &wg, &scanned)
	}

	// Progress printer
	done := make(chan bool)
	go func() {
		for {
			select {
			case <-done:
				return
			default:
				current := atomic.LoadInt64(&scanned)
				fmt.Printf("\rProgress: %d/%d ports scanned", current, totalPorts)
				time.Sleep(100 * time.Millisecond)
			}
		}
	}()

	// send ports to workers
	go func() {
		for port := firstPort; port <= lastPort; port++ {
			ports <- port
		}
		close(ports) // signals that all the ports have been sent
	}()

	// collector goroutine so we can close the results channel when all the workers are done
	go func() {
		wg.Wait()      // blocks until the counter returns to zero (all the workers to finish, call Done())
		close(results) // closes the channel for sending -- not for receiving
	}()

	for result := range results {
		openPorts = append(openPorts, result)
	}

	done <- true
	fmt.Printf("\rProgress: %d/%d ports scanned\n", totalPorts, totalPorts)

	sort.Slice(openPorts, func(i, j int) bool { return openPorts[i].port < openPorts[j].port })
	fmt.Println("\n--- Scan Complete ---")
	if len(openPorts) == 0 {
		fmt.Println("No open ports found")
	} else {
		fmt.Printf("Scanned %d ports on %s\n", totalPorts, hostName)
		fmt.Printf("Found %d open port(s):\n\n", len(openPorts))
		fmt.Printf("  %-6s %-7s %-15s %s\n", "STATE", "PORT", "SERVICE", "BANNER")
		for _, r := range openPorts {
			fmt.Printf("  %-6s %-7d %-15s %s\n", "[OPEN]", r.port, serviceName(r.port), r.banner)
		}
	}
	fmt.Println()
}
