package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type counters struct {
	total, idle, rx, tx uint64
	at                  time.Time
}

type sample struct {
	Services   services `json:"services"`
	CPU        int      `json:"cpu"`
	Memory     uint64   `json:"memory"`
	MemoryUsed uint64   `json:"memoryUsed"`
	Disk       uint64   `json:"disk"`
	DiskUsed   uint64   `json:"diskUsed"`
	RX         uint64   `json:"rx"`
	TX         uint64   `json:"tx"`
	Uptime     uint64   `json:"uptime"`
	Cores      int      `json:"cores"`
	Kernel     string   `json:"kernel"`
	Arch       string   `json:"arch"`
}

func read(path string) (string, error) {
	data, err := os.ReadFile("/proc/" + path)
	return strings.TrimSpace(string(data)), err
}

func snapshot() (counters, error) {
	c := counters{at: time.Now()}
	stat, err := read("stat")
	if err != nil {
		return c, err
	}
	fields := strings.Fields(strings.SplitN(stat, "\n", 2)[0])
	if len(fields) < 9 || fields[0] != "cpu" {
		return c, errors.New("missing CPU counters")
	}
	// Guest counters are already included in user and nice.
	for i, raw := range fields[1:9] {
		ticks, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return c, err
		}
		c.total += ticks
		if i == 3 || i == 4 {
			c.idle += ticks
		}
	}
	netdev, err := read("net/dev")
	if err != nil {
		return c, err
	}
	for _, line := range strings.Split(netdev, "\n") {
		name, values, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		parts := strings.Fields(values)
		if len(parts) < 9 {
			return c, errors.New("missing network counters")
		}
		rx, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			return c, err
		}
		tx, err := strconv.ParseUint(parts[8], 10, 64)
		if err != nil {
			return c, err
		}
		c.rx += rx
		c.tx += tx
	}
	return c, nil
}

func rate(before, after uint64, seconds float64) uint64 {
	if after < before || seconds <= 0 {
		return 0
	}
	return uint64(float64(after-before) / seconds)
}

func collect(prev, now counters, diskPath string) (sample, error) {
	s := sample{Cores: runtime.NumCPU(), Arch: runtime.GOARCH}
	if now.total <= prev.total || now.idle < prev.idle || now.idle-prev.idle > now.total-prev.total {
		return s, errors.New("CPU counters reset")
	}
	s.CPU = int(100*(1-float64(now.idle-prev.idle)/float64(now.total-prev.total)) + .5)
	elapsed := now.at.Sub(prev.at).Seconds()
	s.RX = rate(prev.rx, now.rx, elapsed)
	s.TX = rate(prev.tx, now.tx, elapsed)
	mem, err := read("meminfo")
	if err != nil {
		return s, err
	}
	var available uint64
	var found bool
	for _, line := range strings.Split(mem, "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d", &s.Memory)
		}
		if strings.HasPrefix(line, "MemAvailable:") {
			_, err := fmt.Sscanf(line, "MemAvailable: %d", &available)
			found = err == nil
		}
	}
	if !found || s.Memory == 0 || available > s.Memory {
		return s, errors.New("missing memory counters")
	}
	s.MemoryUsed = (s.Memory - available) * 1024
	s.Memory *= 1024
	var fs syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &fs); err != nil {
		return s, err
	}
	s.Disk = fs.Blocks * uint64(fs.Bsize)
	s.DiskUsed = (fs.Blocks - fs.Bfree) * uint64(fs.Bsize)
	uptime, err := read("uptime")
	if err != nil {
		return s, err
	}
	var seconds float64
	if _, err := fmt.Sscan(uptime, &seconds); err != nil {
		return s, err
	}
	s.Uptime = uint64(seconds)
	s.Kernel, err = read("sys/kernel/osrelease")
	return s, err
}

func report(client *http.Client, endpoint, token string, s sample) error {
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode != 204 {
		return fmt.Errorf("report rejected: HTTP %d", res.StatusCode)
	}
	return nil
}

func main() {
	origin, err := url.Parse(os.Getenv("OVERLINE_URL"))
	if err != nil || origin.Hostname() == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || (origin.Path != "" && origin.Path != "/") {
		log.Fatal("Set OVERLINE_URL to the Overline HTTPS origin")
	}
	host := origin.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if origin.Scheme != "https" && !(local && origin.Scheme == "http") {
		log.Fatal("HTTPS is required outside loopback")
	}
	token := os.Getenv("OVERLINE_TOKEN")
	if len(token) != 47 || !strings.HasPrefix(token, "ova_") {
		log.Fatal("Set OVERLINE_TOKEN to the server reporting token")
	}
	disk := os.Getenv("OVERLINE_DISK_PATH")
	if disk == "" {
		disk = "/"
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	previous, err := snapshot()
	if err != nil {
		log.Fatal(err)
	}
	time.Sleep(time.Second)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	connected := false
	for {
		current, err := snapshot()
		if err == nil {
			var metrics sample
			metrics, err = collect(previous, current, disk)
			previous = current
			if err == nil {
				metrics.Services = collectServices("/overline")
				err = report(client, origin.JoinPath("v1/agent/report").String(), token, metrics)
			}
		}
		if err != nil {
			log.Print(err)
		} else if !connected {
			log.Print("Reporting to Overline")
		}
		connected = err == nil
		<-ticker.C
	}
}
