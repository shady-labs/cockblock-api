package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (c *client) browserLogin(kind, access string, open func(string)) (any, error) {
	if c.token != "" {
		return nil, errors.New("unset DOWNBAD_TOKEN before interactive login")
	}
	started, err := c.request("POST", "/v1/authorization/start", object{"client": kind, "access": access})
	if err != nil {
		return nil, err
	}
	id, _ := started["id"].(string)
	code, _ := started["code"].(string)
	verifier, _ := started["verifier"].(string)
	if uuid.Validate(id) != nil || !regexp.MustCompile("^[A-F0-9]{8}$").MatchString(code) || !regexp.MustCompile("^[A-Za-z0-9_-]{43}$").MatchString(verifier) {
		return nil, errors.New("invalid sign-in request")
	}
	link := c.origin + "/app#developers?request=" + id
	fmt.Fprintln(os.Stderr, "Open", link, "and enter this code within five minutes:", code)
	open(link)
	until := time.Now().Add(5 * time.Minute)
	for time.Now().Before(until) {
		result, err := c.request("POST", "/v1/authorization/poll", object{"id": id, "client": kind, "verifier": verifier})
		if err != nil {
			return nil, err
		}
		switch result["state"] {
		case "pending":
			time.Sleep(3 * time.Second)
		case "approve":
			c.token, _ = result["token"].(string)
			if !developerKey.MatchString(c.token) || !strings.HasPrefix(c.token, "dba_") {
				return nil, errors.New("invalid login response")
			}
			suffix := ""
			if kind == "mcp" {
				suffix = ".mcp"
			}
			if err := c.saveCredential(suffix); err != nil {
				return nil, err
			}
			return object{"client": kind, "workspace": result["workspace"], "expires": result["expires"]}, nil
		default:
			return nil, errors.New("sign-in denied")
		}
	}
	return nil, errors.New("request expired. Start login again")
}

// A separate origin-bound grant keeps CLI write credentials out of MCP.
// Each stdin line is one JSON-RPC message. Never forward arbitrary URLs.
func (c *client) bridge(in io.Reader, out io.Writer) error {
	c.token = ""
	if err := c.loadCredential(".mcp"); err != nil || !strings.HasPrefix(c.token, "dba_") {
		return errors.New("run downbad login --mcp first")
	}
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), 65538)
	for scan.Scan() {
		if !json.Valid(scan.Bytes()) {
			return errors.New("invalid MCP request")
		}
		req, err := http.NewRequest("POST", c.origin+"/mcp", bytes.NewReader(scan.Bytes()))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := transport.Do(req)
		if err != nil {
			return errors.New("MCP connection failed")
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == 202 {
			continue
		}
		var line bytes.Buffer
		if err != nil || resp.StatusCode != 200 || json.Compact(&line, data) != nil {
			return errors.New("MCP unavailable. Check downbad login --mcp")
		}
		if _, err = fmt.Fprintln(out, line.String()); err != nil {
			return err
		}
	}
	return scan.Err()
}
