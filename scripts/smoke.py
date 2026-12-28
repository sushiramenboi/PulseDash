"""Offline integration tests for the actual binary. No external hosts or sockets."""
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile

from classic_smoke import BINARY, size, terminal, wait_for


def cli(*args, env=None):
    return subprocess.check_output([BINARY, *args], env=env, timeout=12, text=True)


def check_dashboard():
    with terminal("demo", classic=False) as (fd, proc):
        wait_for(fd, "n8n exited")
        for keys, text in [
            (b"p", "PAUSED"), (b"p", "DEMO"), (b"a", "All servers"),
            (b"\x1b[B\r", "[T] Shell"), (b"sss", "SSH (simulated)"),
            (b"9\r", "/srv/demo-shop"), (b"\x1b[D1", "[1] Overview"),
            (b"n", "NETSCOPE"), (b"\x1b", "[1] Overview"),
            (b"i", "PULSECLI"), (b"\x1b", "[1] Overview"), (b"4x", "Read only"),
            (b"1?", "Keyboard shortcuts"), (b"1", "n8n exited"),
        ]:
            os.write(fd, keys)
            wait_for(fd, text)
        for w,h,text in [(46,12,"resize"),(60,16,"[8] Logs"),(80,24,"4 running"),(132,36,"Websites & APIs")]:
            size(fd,w,h)
            proc.send_signal(signal.SIGWINCH)
            wait_for(fd,text)
    print("PASS   host switching, pause, files, NetScope, incidents, shortcuts, resize, terminal reset")


def check_snapshot():
    demo = json.loads(cli("demo", "--json"))
    assert demo["demo"] and len(demo["hosts"]) == 4
    assert demo["hosts"][0]["rx_mbps"] > 0
    assert [h["alerts"] for h in demo["hosts"]] == [1,0,0,0]
    assert "n8n exited" in cli("demo","--once","--width","80","--height","24")
    assert "PULSECLI" in cli("classic","demo","--once")
    assert "NETSCOPE" in cli("net","demo","--once")
    local=json.loads(cli("--no-discovery","--json"))
    assert not local["demo"] and len(local["hosts"])==1
    assert local["hosts"][0]["method"]=="Local"
    assert {r["kind"] for r in local["hosts"][0]["frame"]["Readings"]}=={"system"}
    print("PASS   offline snapshots, embedded tools and live local-only sampling")


def check_ssh_fixture():
    # Isolate PATH to this test double. The system ssh binary is unreachable.
    with tempfile.TemporaryDirectory() as d:
        base=Path(d)
        path=base/"fleet.json"
        host={"name":"test","ssh":"fixture.invalid","directory":d,
              "services":["nginx"],"checks":{"docker":True,"databases":[{"name":"pg","engine":"postgres"}]}}
        path.write_text(json.dumps({"hosts":[host]}))
        stub=base/"ssh"
        stub.write_text("#!/bin/sh\nexec \"$TEST_PYTHON\" -I -B \"$TEST_FIXTURE\" \"$@\"\n")
        stub.chmod(0o700)
        env=dict(os.environ,PATH=d,TEST_PYTHON=sys.executable,TEST_FIXTURE=str(Path(__file__).with_name("probe_fixture.py").resolve()))
        assert "Valid" in cli("validate","--fleet",path,env=env)
        assert "SSH" in cli("servers","--fleet",path,env=env)
        host=json.loads(cli("--fleet",path,"--json",env=env))["hosts"][0]
        assert not host.get("problem"), host
        assert host["rx_mbps"]==0 and host["tx_mbps"]==0
        records={r["name"]:r for r in host["frame"]["Readings"]}
        assert set(records)=={"host","pg","docker/api","docker/jobs"}, records
        assert records["host"]["state"]=="ok" and not records["host"]["local"]
        assert records["docker/jobs"]["state"]=="down" and records["docker/api"]["state"]=="ok"
        assert host["alerts"]==1 and records["pg"]["state"]=="ok",host
        assert records["docker/api"]["container"]["ports"][0]["PublicPort"]==8888
        assert any(s["port"]==8888 for s in host["suggestions"])
        preview=cli("--fleet",path,"--once",env=env)
        for s in ["Fixture Linux","nginx","postgres","api","jobs","eth0","fleet.json","SSH"]:
            assert s in preview, (s,preview[:350])
        stub.write_text("#!/bin/sh\nexit 1\n")
        failed=json.loads(cli("--fleet",path,"--json",env=env))["hosts"][0]
        assert failed["problem"].startswith("SSH unavailable") and failed["rx_mbps"] is None
    print("PASS   embedded Linux collector, SSH test double, Docker, database, service, files and disconnect")


if __name__=="__main__":
    check_dashboard()
    check_snapshot()
    check_ssh_fixture()
