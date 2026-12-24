//go:build windows || darwin

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
)

type reading struct {
	at          time.Time
	rx, tx      uint64
	busy, total float64
}

func readCounters() (reading, error) {
	var r reading
	t, err := cpu.Times(false)
	if err != nil || len(t) == 0 {
		return r, errors.New("cannot read CPU counters")
	}
	r.total = t[0].Total()
	r.busy = r.total - t[0].Idle - t[0].Iowait
	nets, err := gnet.IOCounters(true)
	if err != nil {
		return r, err
	}
	for _, n := range nets {
		if n.Name == "lo0" || strings.Contains(strings.ToLower(n.Name), "loopback") {
			continue
		}
		r.rx += n.BytesRecv
		r.tx += n.BytesSent
	}
	r.at = time.Now()
	return r, nil
}

func measure(before, after reading, volume string) (sample, error) {
	s := sample{OS: runtime.GOOS, Cores: runtime.NumCPU(), Arch: runtime.GOARCH}
	if after.total <= before.total || after.busy < before.busy {
		return s, errors.New("CPU counters reset")
	}
	s.CPU = min(100, int(100*(after.busy-before.busy)/(after.total-before.total)+.5))
	elapsed := after.at.Sub(before.at).Seconds()
	s.RX = rate(before.rx, after.rx, elapsed)
	s.TX = rate(before.tx, after.tx, elapsed)
	m, err := mem.VirtualMemory()
	if err != nil {
		return s, err
	}
	s.Memory = m.Total
	s.MemoryUsed = m.Total - min(m.Available, m.Total)
	d, err := disk.Usage(volume)
	if err != nil {
		return s, err
	}
	s.Disk = d.Total
	s.DiskUsed = d.Total - min(d.Total, d.Free)
	s.Uptime, err = host.Uptime()
	if err != nil {
		return s, err
	}
	s.Kernel, err = host.KernelVersion()
	if err != nil || s.Kernel == "" || s.Memory == 0 || s.Disk == 0 {
		return s, errors.New("host metrics unavailable")
	}
	return s, nil
}

func desktopServices(ctx context.Context, dir string, docker bool) services {
	if runtime.GOOS == "windows" || !docker {
		return collectServicesContext(ctx, dir, false)
	}
	dockerContext, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	data, err := exec.CommandContext(dockerContext, "docker", "ps", "-a", "--format", "{{.Names}}\\t{{.State}}\\t{{.Status}}").Output()
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "docker"), data, 0600)
	}
	result := collectServicesContext(ctx, dir, true)
	if err != nil {
		result.Docker = "stale"
		result.Containers = []containerStatus{}
	}
	return result
}

var client = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func run(ctx context.Context, dir string, c config, logError func(error)) {
	var previous reading
	for ctx.Err() == nil {
		started := time.Now()
		next := started.Add(30 * time.Second)
		current, err := readCounters()
		if err == nil {
			if previous.at.IsZero() {
				next = started.Add(time.Second)
			} else {
				var s sample
				s, err = measure(previous, current, dir)
				if err == nil {
					s.Services = desktopServices(ctx, dir, c.Docker)
					err = report(ctx, client, c.Origin+"/v1/agent/report", c.Token, s)
				}
			}
			previous = current
		}
		if err != nil && ctx.Err() == nil {
			logError(err)
		}
		timer := time.NewTimer(max(time.Second, time.Until(next)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
