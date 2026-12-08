package proxycheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"golang.org/x/net/proxy"
)

const DefaultCheckURL = "https://api.ipify.org?format=json"

type Result struct {
	Status    string
	ExitIP    string
	LatencyMs int
	Error     string
}

func Check(ctx context.Context, host string, port int, username, password, checkURL string) Result {
	if checkURL == "" {
		checkURL = DefaultCheckURL
	}
	addr := fmt.Sprintf("%s:%d", host, port)

	var auth *proxy.Auth
	if username != "" {
		auth = &proxy.Auth{User: username, Password: password}
	}
	dialer, err := proxy.SOCKS5("tcp", addr, auth, &net.Dialer{Timeout: 5 * time.Second})
	if err != nil {
		return Result{Status: "dead", Error: fmt.Sprintf("SOCKS5 dialer: %v", err)}
	}

	contextDialer, ok := dialer.(proxy.ContextDialer)
	if !ok {
		return Result{Status: "dead", Error: "SOCKS5 dialer does not support context"}
	}

	transport := &http.Transport{
		DialContext: contextDialer.DialContext,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   8 * time.Second,
	}
	defer client.CloseIdleConnections()

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, "GET", checkURL, nil)
	if err != nil {
		return Result{Status: "dead", Error: fmt.Sprintf("request: %v", err)}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{Status: "dead", Error: fmt.Sprintf("connect: %v", err)}
	}
	defer resp.Body.Close()
	latency := int(time.Since(start).Milliseconds())

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return Result{Status: "dead", LatencyMs: latency, Error: fmt.Sprintf("read body: %v", err)}
	}
	if resp.StatusCode != 200 {
		return Result{Status: "dead", LatencyMs: latency, Error: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}

	var ipResp struct {
		IP string `json:"ip"`
	}
	if err := json.Unmarshal(body, &ipResp); err != nil {
		// ipify without format=json returns plain text.
		ipResp.IP = string(body)
	}
	ip := ipResp.IP
	if ip == "" {
		ip = string(body)
	}

	return Result{Status: "live", ExitIP: ip, LatencyMs: latency}
}
