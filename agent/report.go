package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type sample struct {
	OS         string   `json:"os"`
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

func rate(before, after uint64, seconds float64) uint64 {
	if after < before || seconds <= 0 {
		return 0
	}
	return uint64(float64(after-before) / seconds)
}

func report(ctx context.Context, client *http.Client, endpoint, token string, s sample) error {
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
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
