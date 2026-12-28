// Package demo feeds an entirely synthetic Demo Shop incident through the
// ordinary monitoring engine. It has no I/O and needs no infrastructure.
package demo

import (
	"fmt"
	"math"
	"pulsedash/internal/engine"
	"pulsedash/internal/host"
	"pulsedash/internal/model"
	"time"
)

const Step = 500 * time.Millisecond

type Scenario struct {
	Engine *engine.Engine
	step   int
}

func New(now time.Time) *Scenario {
	d := &Scenario{step: -120, Engine: engine.New(map[string][]string{
		"demo-shop": {"proxy"}, "proxy": {"api"}, "api": {"postgres", "docker/api"}, "postgres": {"docker/postgres"},
	})}
	for d.step <= 0 {
		d.Next(now.Add(time.Duration(d.step) * Step))
	}
	return d
}

func (d *Scenario) Next(now time.Time) {
	// Start the demo at second 28, just inside the outage.
	p := (d.step + 1496) % 144
	x := float64(d.step)
	d.step++
	load := p >= 40 && p < 70
	locked := p >= 44 && p < 66
	slow := p >= 48 && p < 70
	fail := p >= 52 && p < 64
	wave := math.Sin(x/3)*4 + math.Cos(x/1.8)*3
	cpu, ram, dbCPU := 24+wave*1.7, 10.5+wave/9, 18+wave
	if load {
		cpu = 93 + wave*0.8
		ram += 4.5
		dbCPU = 148 + wave*3
	}
	const GB = 1 << 30
	h := model.Host{CPU: cpu, MemoryUsed: uint64(ram * GB), MemoryTotal: 24 * GB, DiskUsed: 347 * GB, DiskTotal: 931 * GB, Receive: (16 + wave) * 95000, Send: (11 - wave) * 48000, Read: cpu * 90000, Write: cpu * 62000, Uptime: 194102 + int64(d.step/2)}
	var b model.Batch
	add := func(r model.Reading) { r.At = now; b.Readings = append(b.Readings, r) }
	add(host.Reading(h, now))
	for _, v := range []struct {
		name     string
		cpu, ram float64
	}{{"api", cpu * 0.4, 0.68}, {"postgres", dbCPU, ram / 4}} {
		add(model.Reading{Name: "docker/" + v.name, Kind: "docker", Local: true, State: model.OK, Detail: "Running · healthy", Container: &model.Container{Health: "healthy", CPU: v.cpu, Memory: uint64(v.ram * GB), Limit: 6 * GB}})
	}
	db := model.Database{Engine: "postgres", Authenticated: true, Sessions: 14, Active: 3}
	state := model.OK
	delay := 4.
	if locked {
		db.Waiting = 3
		db.Active = 19
		db.Sessions = 43
		state = model.Slow
		delay = 186
	}
	add(model.Reading{Name: "postgres", Kind: "db", DB: &db, Local: true, Latency: delay, State: state, Detail: fmt.Sprintf("%d active · %d lock waits", db.Active, db.Waiting)})
	for i, name := range []string{"api", "demo-shop", "frontend"} {
		code := 200
		state = model.OK
		delay := []float64{69, 122, 38}[i] + 2*wave
		if slow && i != 2 {
			state = model.Slow
			delay = 1780 + wave*42
		}
		if fail && i == 1 {
			code = 504
			state = model.Down
			delay = 2500
		}
		days := 48
		detail := fmt.Sprintf("HTTP %d", code)
		if state == model.Slow {
			detail += " · response over 750 ms"
		}
		if state == model.Down {
			detail += " · gateway timeout"
		}
		add(model.Reading{Name: name, Kind: "web", Local: name != "demo-shop", Web: &model.Web{Result: map[int]string{200: "success", 504: "http_timeout"}[code], Status: code, FirstByte: delay - 5, Reused: true, DNS: -1, TLS: -1, Connect: -1, Bytes: 128, CertDays: &days}, State: state, Latency: delay, Detail: detail})
	}
	log := func(name, level, msg string) {
		b.Events = append(b.Events, model.Event{Source: name, Level: level, Message: msg})
	}
	switch p {
	case 40:
		log("ingestion", model.Info, "Demo Shop import started")
	case 45:
		log("postgres", model.Warn, "3 sessions waiting for locks")
	case 49:
		log("api", model.Error, "Database connection wait exceeded 1 s")
	case 51:
		log("proxy", model.Error, "Upstream timed out on /api/awards")
	case 55:
		log("api", model.Error, "Request deadline exceeded")
	case 60:
		log("ingestion", model.Info, "Batch committed · 10,000 rows reported")
	case 66:
		log("postgres", model.Info, "Lock waits cleared")
	case 71:
		log("api", model.Info, "GET /api/awards 200 · 84 ms")
	default:
		if p%6 == 0 && !slow {
			log("proxy", model.Info, "GET /api/market 200")
		}
	}
	d.Engine.Apply(b, now)
	d.Engine.Tick(now)
}
