"""Run the embedded Linux collector in a local fixture with no network calls."""
import os
import io
import json
import sys
from unittest.mock import patch

if sys.argv[-1].startswith("echo PulseDash-"):
    print("PulseDash-%OS%-:OS")
    sys.exit(0)
assert sys.argv[-6:] == ["fixture.invalid","python3","-I","-B","-u","-"]
assert "-oBatchMode=yes" in sys.argv and "-oStrictHostKeyChecking=yes" in sys.argv
body=sys.stdin.read()
if "python-old" in body:
    print("pulse-linux")
    sys.exit(0)
ns={"__name__":"fixture"}
with patch.object(sys,"platform","linux"):
    exec(compile(body,"<collector>","exec"),ns)
cfg=ns["CFG"]
assert cfg["once"] and cfg["mode"]=="sample"
assert cfg["checks"]["databases"][0]["port"]==5432
assert os.path.samefile(cfg["root"],os.environ["PATH"])
# All Linux-specific files are virtual. The listing uses only the temporary directory.
ticks=iter(["cpu 10 0 10 80 0 0 0 0","cpu 15 0 15 120 0 0 0 0"])
files={
    "/proc/net/dev":"header\nheader\neth0: 125 0 0 0 0 0 0 0 275 0 0 0 0 0 0 0",
    "/proc/net/route":"header\neth0 00000000 00",
    "/sys/class/net/eth0/ifindex":"2",
    "/proc/meminfo":"MemTotal: 1048576 kB\nMemAvailable: 700000 kB\nMemFree: 600000 kB",
    "/etc/os-release":'PRETTY_NAME="Fixture Linux"',
    "/proc/uptime":"4567.89 98.76",
    "/proc/net/tcp":"1: x x 01",
}
def run(*args,**kwargs):
    if args[0]=="ps":
        return "233 4.5 2048 postgres\n"
    if args[0]=="systemctl" and args[1]=="list-units":
        return "nginx.service loaded active running test"
    if args[0]=="ss":
        return 'LISTEN 0 512 0.0.0.0:9090 0.0.0.0:* users:(("nginx",pid=99,fd=8))'
    if args[0]=="docker":
        if args[3]=="stats":
            return "api 4.2% 128MiB / 8GiB"
    raise AssertionError(args)
ns["read"]=lambda p: next(ticks) if p=="/proc/stat" else files.get(p,"")
ns["run"]=run
def docker_list(path):
    if "/run/user/" not in path:
        raise FileNotFoundError()
    return [{"Id":"abcdef012345","Names":["/api"],"State":"running","Status":"Up (healthy)",
             "Ports":[{"IP":"0.0.0.0","PublicPort":8888,"PrivatePort":8000,"Type":"tcp"}]},
            {"Id":"123456abcdef","Names":["/jobs"],"State":"exited"}]
with patch("socket.socket") as factory:
    peer=factory.return_value.__enter__.return_value
    payload=json.dumps(docker_list("/run/user/fixture")).encode()
    peer.makefile.return_value=io.BytesIO(b"HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n"+payload)
    assert ns["docker_list"]("/fixture.sock")[0]["Names"]==["/api"]
    assert b"GET /containers/json?all=1" in peer.sendall.call_args_list[0].args[0]
def denied(path):
    raise PermissionError()
ns["docker_list"]=denied
assert "denied" in ns["docker"]()["DockerError"]
ns["docker_list"]=lambda _: []
assert ns["docker"]()["Containers"]==[]
ns["docker_list"]=docker_list
link=ns["net"]()[0]
assert link["Name"]=="eth0" and link["Primary"] and link["TX"]==275
assert ns["docker"]()["Containers"][0]["Memory"]==128*(1024**2)
assert ns["size"]("2.5GB")==2500000000
cfg["rel"]=".."
assert ns["listing"]()["Problem"]
cfg["rel"]="."
with patch("socket.create_connection") as conn:
    peer=conn.return_value.__enter__.return_value
    peer.recv.return_value=b"S"
    with patch.object(sys,"platform","linux"):
        ns["monitor"]()
    assert conn.call_count==1
    peer.recv.return_value=bytes([10,0,0,0,10])
    assert ns["dbcheck"]({"name":"my","engine":"mysql","port":3306})["Ready"]
    peer.recv.return_value=b""
    assert not ns["dbcheck"]({"name":"my","engine":"mysql","port":3306})["Ready"]

cfg.update(verb="http",item="8123",rel="/api/health",kind="v4")
with patch("http.client.HTTPConnection") as client:
    client.return_value.getresponse.return_value.status=204
    assert ns["check_one"]()["Status"]==204
    client.assert_called_once_with("127.0.0.1",8123,timeout=4)
    assert client.return_value.request.call_args.args==("GET","/api/health")
cfg.update(verb="postgres",item="15432")
with patch("socket.create_connection") as conn:
    conn.return_value.__enter__.return_value.recv.return_value=b"N"
    assert ns["check_one"]()["Ready"]
    conn.assert_called_once_with(("127.0.0.1",15432),timeout=1.5)
