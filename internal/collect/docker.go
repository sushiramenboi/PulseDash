package collect

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

type dockerAPI struct {
	engine   string
	client   *http.Client
	previous map[string]cpuStats
}

func newDocker() *dockerAPI { return dockerAt(endpoint{"", socket()}) }
func dockerAt(ep endpoint) *dockerAPI {
	// Ignore DOCKER_HOST and CLI contexts. Never start Docker Desktop.
	tr := &http.Transport{MaxConnsPerHost: 16, IdleConnTimeout: 15 * time.Second, ResponseHeaderTimeout: 3 * time.Second, MaxResponseHeaderBytes: 32768,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialDocker(ctx, ep.path)
		}}
	return &dockerAPI{engine: ep.kind, client: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, previous: make(map[string]cpuStats)}
}
func (d *dockerAPI) get(ctx context.Context, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("Docker status %d: %w", resp.StatusCode, os.ErrPermission)
		}
		return nil, fmt.Errorf("Docker status %d", resp.StatusCode)
	}
	return resp.Body, nil
}
func (d *dockerAPI) fetch(ctx context.Context, path string, dst any) error {
	body, err := d.get(ctx, path)
	if err != nil {
		return err
	}
	defer body.Close()
	return json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(dst)
}

type cpuStats struct {
	Usage struct {
		Total uint64 `json:"total_usage"`
	} `json:"cpu_usage"`
	System uint64 `json:"system_cpu_usage"`
	CPUs   uint64 `json:"online_cpus"`
}
type stats struct {
	CPU    cpuStats `json:"cpu_stats"`
	Pre    cpuStats `json:"precpu_stats"`
	Memory struct {
		Usage, Limit uint64
		Stats        struct {
			Inactive      uint64 `json:"inactive_file"`
			TotalInactive uint64 `json:"total_inactive_file"`
		}
	} `json:"memory_stats"`
	Networks map[string]struct {
		RX uint64 `json:"rx_bytes"`
		TX uint64 `json:"tx_bytes"`
	}
	Block struct {
		IO []struct {
			Op    string
			Value uint64
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

func (s *stats) fill(c *model.Container, prev cpuStats) {
	if prev.System == 0 {
		prev = s.Pre
	}
	c.CPU = -1
	if prev.System > 0 && s.CPU.System > prev.System && s.CPU.Usage.Total >= prev.Usage.Total && s.CPU.CPUs > 0 {
		c.CPU = 100 * float64(s.CPU.Usage.Total-prev.Usage.Total) / float64(s.CPU.System-prev.System) * float64(s.CPU.CPUs)
	}
	cache := max(s.Memory.Stats.Inactive, s.Memory.Stats.TotalInactive)
	c.Memory = s.Memory.Usage - min(s.Memory.Usage, cache)
	c.Limit = s.Memory.Limit
	for _, n := range s.Networks {
		c.RX += n.RX
		c.TX += n.TX
	}
	for _, n := range s.Block.IO {
		switch strings.ToLower(n.Op) {
		case "read":
			c.Read += n.Value
		case "write":
			c.Write += n.Value
		}
	}
}

type listed struct {
	Image         string
	ID            string
	Names         []string
	State, Status string
	Ports         []model.Port
}

func (d *dockerAPI) inventory(parent context.Context, names []string) model.Batch {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	b := model.Batch{Docker: true}
	status := model.Reading{Name: "docker", Kind: "docker", Local: true, State: model.Unknown, Detail: "Docker socket or permission unavailable"}
	var list []listed
	if err := d.fetch(ctx, "/containers/json?all=1", &list); err != nil {
		status.Detail = dockerReason(err)
		d.previous = make(map[string]cpuStats)
		b.Readings = []model.Reading{status}
		return b
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := make(map[string]cpuStats)
	sem := make(chan struct{}, 4)
	seen := map[string]bool{}
	for _, item := range list {
		if len(item.Names) == 0 || !config.ContainerName(item.ID) {
			continue
		}
		name := strings.TrimPrefix(item.Names[0], "/")
		if !config.ContainerName(name) || len(names) > 0 && !slices.Contains(names, name) {
			continue
		}
		if len(seen) == 256 {
			break
		}
		seen[name] = true
		c := &model.Container{Service: model.ImageHint(item.Image), Ports: model.Ports(item.Ports), Engine: d.engine, Running: item.State == "running", ID: item.ID, CPU: -1, Health: "unreported"}
		r := model.Reading{Name: "docker/" + name, Kind: "docker", State: model.OK, Detail: "Running", Local: true, Container: c}
		if item.State != "running" {
			r.State = model.Down
			r.Detail = "Stopped"
			if slices.Contains([]string{"paused", "restarting", "created", "removing", "dead", "exited"}, item.State) {
				r.Detail = item.State
			}
		} else {
			switch {
			case strings.Contains(item.Status, "(unhealthy)"):
				r.State = model.Down
				r.Detail = "Health check failed"
				c.Health = "unhealthy"
			case strings.Contains(item.Status, "(healthy)"):
				r.Detail = "Running · healthy"
				c.Health = "healthy"
			case strings.Contains(item.Status, "health: starting"):
				r.State = model.Unknown
				r.Detail = "Starting"
				c.Health = "starting"
			}
		}
		b.Readings = append(b.Readings, r)
		if item.State != "running" || len(seen) > 16 {
			continue
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				c.Health += " / stats unavailable"
				return
			}
			defer func() { <-sem }()
			var st stats
			if d.fetch(ctx, "/containers/"+id+"/stats?stream=false&one-shot=true", &st) != nil {
				c.Health += " / stats unavailable"
				return
			}
			st.fill(c, d.previous[id])
			mu.Lock()
			next[id] = st.CPU
			mu.Unlock()
		}(item.ID)
	}
	wg.Wait()
	for i := range b.Readings {
		r := &b.Readings[i]
		c := r.Container
		if r.State != model.OK || c == nil {
			continue
		}
		if strings.Contains(c.Health, "stats unavailable") {
			r.State = model.Unknown
			r.Detail = "Running · stats unavailable"
		} else if model.Percent(c.Memory, c.Limit) >= 90 {
			r.State = model.Slow
			r.Detail = "Memory above 90% of container limit"
		} else if c.CPU >= 100 {
			r.State = model.Slow
			r.Detail = fmt.Sprintf("CPU %.0f%% · ≥ 1 logical core", c.CPU)
		}
	}
	d.previous = next
	for _, name := range names {
		if !seen[name] {
			b.Readings = append(b.Readings, model.Reading{Name: "docker/" + name, Kind: "docker", Local: true, State: model.Down, Detail: "Expected container missing"})
		}
	}
	if len(b.Readings) == 0 {
		status.State = model.OK
		status.Detail = "Connected · no containers"
		b.Readings = []model.Reading{status}
	}
	if len(list) > 256 && len(names) == 0 {
		b.Readings = append(b.Readings, model.Reading{Name: "docker", Kind: "docker", State: model.Unknown, Local: true, Detail: "Inventory limited to 256 containers"})
	}
	return b
}

// Docker uses an eight-byte header per frame unless the container has a TTY.
// Keep separate line fragments for stdout and stderr in multiplexed mode.
func streamDocker(ctx context.Context, in io.Reader, name string, send func(model.Batch)) error {
	r := bufio.NewReader(in)
	first, err := r.Peek(1)
	if err != nil {
		return err
	}
	mux := first[0] == 1 || first[0] == 2
	var lines [3]splitter
	var hdr [8]byte
	buf := make([]byte, 8192)
	for ctx.Err() == nil {
		stream, remaining := 0, len(buf)
		if mux {
			if _, err = io.ReadFull(r, hdr[:]); err != nil {
				return err
			}
			if hdr[0] < 1 || hdr[0] > 2 || hdr[1] != 0 || hdr[2] != 0 || hdr[3] != 0 {
				return errors.New("bad log frame")
			}
			stream = int(hdr[0])
			remaining = int(binary.BigEndian.Uint32(hdr[4:]))
			if remaining > 4<<20 {
				return errors.New("oversize log frame")
			}
		}
		for remaining > 0 {
			n, err := r.Read(buf[:min(remaining, len(buf))])
			if n > 0 {
				var b model.Batch
				lines[stream].push(&b, name, buf[:n])
				if len(b.Events) > 0 || b.Dropped > 0 {
					send(b)
				}
				remaining -= n
			}
			if err != nil {
				return err
			}
			if !mux {
				break
			}
		}
	}
	return ctx.Err()
}

func (d *dockerAPI) logs(ctx context.Context, name string, send func(model.Batch)) {
	source := "docker/" + name
	disconnected := false
	for ctx.Err() == nil {
		body, err := d.get(ctx, "/containers/"+name+"/logs?follow=true&tail=0&timestamps=true&stdout=true&stderr=true")
		if err == nil {
			if disconnected {
				send(model.Batch{Events: []model.Event{{Source: source, Level: model.Info, Message: "Container log stream reconnected"}}})
				disconnected = false
			}
			streamDocker(ctx, body, source, send)
			body.Close()
		}
		if !disconnected && ctx.Err() == nil {
			send(model.Batch{Events: []model.Event{{Source: source, Level: model.Warn, Message: "Container logs unavailable · gaps possible"}}})
			disconnected = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}
