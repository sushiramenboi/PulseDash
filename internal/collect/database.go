package collect

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

// A local protocol greeting confirms a listener only. Never infer authentication
// or query performance from a successful handshake.
func greeting(conn net.Conn, engine string) bool {
	if engine == "postgres" {
		// PostgreSQL SSLRequest. Neither credentials nor SQL are sent.
		if _, err := conn.Write([]byte{0, 0, 0, 8, 4, 210, 22, 47}); err != nil {
			return false
		}
		var reply [1]byte
		_, err := io.ReadFull(conn, reply[:])
		return err == nil && (reply[0] == 'S' || reply[0] == 'N')
	}
	var hello [5]byte
	_, err := io.ReadFull(conn, hello[:])
	return err == nil && binary.LittleEndian.Uint32(hello[:4]) >= 5 && hello[3] == 0 && hello[4] == 10
}

const pgStats = `SELECT count(*),count(*) FILTER (WHERE state='active'),count(*) FILTER (WHERE wait_event_type='Lock') FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()`
const myStats = `SELECT COUNT(*),COALESCE(SUM(COMMAND<>'Sleep'),0),COALESCE(SUM(STATE LIKE '%lock%'),0) FROM performance_schema.processlist WHERE ID<>CONNECTION_ID()`

func statsCommand(ctx context.Context, d config.Database) (*exec.Cmd, error) {
	port := strconv.Itoa(d.Port)
	var c *exec.Cmd
	var variable string
	if d.Engine == "postgres" {
		c = exec.CommandContext(ctx, "psql", "-X", "-w", "-At", "-F", "\t", "-h", "127.0.0.1", "-p", port, "-U", d.User, "-d", d.Database, "-c", pgStats)
		variable = "PGPASSWORD"
	} else {
		args := []string{"--no-defaults", "--no-login-paths", "--protocol=TCP", "--host=127.0.0.1", "--port=" + port, "--user=" + d.User, "--batch", "--skip-column-names", "--connect-timeout=2", "--execute", myStats}
		if d.Database != "" {
			args = append(args, "--database="+d.Database)
		}
		c = exec.CommandContext(ctx, "mysql", args...)
		variable = "MYSQL_PWD"
	}
	// No inherited service profiles, shell startup, or user-supplied SQL.
	c.Env = []string{"HOME=" + os.DevNull, "LC_ALL=C", "PGPASSFILE=" + os.DevNull, "PGCONNECT_TIMEOUT=2", "PGOPTIONS=-c default_transaction_read_only=on -c statement_timeout=1800"}
	if d.PasswordEnv != "" {
		pass, ok := os.LookupEnv(d.PasswordEnv)
		if !ok || pass == "" {
			return nil, fmt.Errorf("missing credential")
		}
		c.Env = append(c.Env, variable+"="+pass)
	}
	c.WaitDelay = 250 * time.Millisecond
	return c, nil
}

func queryStats(ctx context.Context, d config.Database, r *model.Reading) {
	c, err := statsCommand(ctx, d)
	if err != nil {
		r.Detail = "Protocol ready · credential missing"
		return
	}
	if c.Err != nil {
		r.Detail = "Protocol ready · database CLI missing"
		return
	}
	out, err := c.Output()
	if err != nil {
		r.Detail = "Protocol ready · query failed or unauthorized"
		return
	}
	db := r.DB
	if n, err := fmt.Fscan(strings.NewReader(string(out)), &db.Sessions, &db.Active, &db.Waiting); n != 3 || err != nil {
		r.Detail = "Protocol ready · invalid stats"
		return
	}
	db.Authenticated = true
	r.State = model.OK
	r.Detail = fmt.Sprintf("%d sessions · %d active · %d lock waits", db.Sessions, db.Active, db.Waiting)
	if db.Waiting > 0 {
		r.State = model.Slow
	}
}

func database(ctx context.Context, d config.Database) model.Reading {
	return databaseAt(ctx, d, "127.0.0.1")
}
func databaseAt(ctx context.Context, d config.Database, ip string) model.Reading {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r := model.Reading{Name: d.Name, Kind: "db", Local: true, State: model.Down, Detail: "Local listener unavailable", DB: &model.Database{Engine: d.Engine}}
	dial := net.Dialer{Timeout: time.Second}
	conn, err := dial.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(d.Port)))
	if err == nil {
		conn.SetDeadline(start.Add(1500 * time.Millisecond))
		ok := greeting(conn, d.Engine)
		conn.Close()
		if ok {
			r.State = model.OK
			r.Detail = "Protocol ready · login untested"
			if d.User != "" {
				r.State = model.Unknown
				queryStats(ctx, d, &r)
			}
		} else {
			r.Detail = "No valid database greeting"
		}
	}
	if errors.Is(err, os.ErrPermission) {
		r.State = model.Unknown
		r.Detail = "Network access denied"
	}
	r.At = time.Now()
	r.Latency = ms(r.At.Sub(start))
	if r.State == model.OK && r.Latency >= 750 {
		r.State = model.Slow
		r.Detail += " · slow check"
	}
	return r
}
