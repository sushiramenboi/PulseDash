package collect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"pulsedash/internal/config"
	"pulsedash/internal/model"
	"regexp"
	"strconv"
	"time"
)

// StartWeb never associates observer resources with an SSH host.
func StartWeb(ctx context.Context, targets []config.Target, once bool) *Session {
	return startSession(ctx, config.Config{Targets: targets}, once, newWebClient(), false, nil)
}
func StartDashboard(ctx context.Context, c config.Config, once bool, engine string) *Session {
	var selected *dockerAPI
	if c.Docker {
		selected = chooseDocker(ctx, endpoints(engine), c.Containers)
	}
	return startSession(ctx, c, once, newWebClient(), true, selected)
}
func Response(status int) (string, string, string) { return response(status) }
func CheckLocal(ctx context.Context, engine, ip string, port int, path, name string) model.Reading {
	if ip != "127.0.0.1" && ip != "::1" {
		return model.Reading{Name: name, State: model.Unknown, Detail: "Invalid loopback address"}
	}
	if engine == "postgres" || engine == "mysql" {
		return databaseAt(ctx, config.Database{Name: name, Port: port, Engine: engine}, ip)
	}
	c := newWebClient()
	defer c.CloseIdleConnections()
	return probe(ctx, c, config.Target{Name: name, URL: engine + "://" + net.JoinHostPort(ip, strconv.Itoa(port)) + path, Interval: 30, Timeout: 4, SlowMS: 750})
}

func FilterLog(name, text string) model.Event { return parseLog(name, []byte(text)) }
func ChangeContainer(ctx context.Context, id, op, engine string) error {
	if !regexp.MustCompile("^[0-9a-f]{12,64}$").MatchString(id) || (op != "start" && op != "stop" && op != "restart") {
		return fmt.Errorf("invalid Docker action")
	}
	var d *dockerAPI
	for _, ep := range endpoints("auto") {
		if ep.kind == engine {
			d = dockerAt(ep)
			break
		}
	}
	if d == nil {
		return fmt.Errorf("selected Docker engine disappeared")
	}
	defer d.client.CloseIdleConnections()
	d.client.Transport.(*http.Transport).ResponseHeaderTimeout = 18 * time.Second
	req, err := http.NewRequestWithContext(ctx, "POST", "http://docker/containers/"+id+"/"+op, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 && resp.StatusCode != 304 {
		return fmt.Errorf("Docker returned %d", resp.StatusCode)
	}
	return nil
}
