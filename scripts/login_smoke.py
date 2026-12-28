"""Drive the real server picker with a temporary HOME and a local SSH double."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
from classic_smoke import BINARY,terminal,wait_for,size


# Only the test double is on PATH. No real ssh, remote machines or credentials.
STUB = r'''#!/bin/sh
case "$*" in
  *"-O exit"*) echo closed >> "$HOME/audit"; exit 0;;
  *"ControlMaster=yes"*)
    case "$*" in
      *fail.invalid*) exit 255;;
      *"StrictHostKeyChecking=ask"*) ;;
      *) exit 2;;
    esac
    for opt in "$@"; do
      case "$opt" in
        -oControlPath=*) ctl=${opt#-oControlPath=}; : > "$ctl";;
      esac
    done
    echo login >> "$HOME/audit"
    echo "PulseDash-%OS%-:OS"
    exit 0;;
esac
case "$*" in
 *"StrictHostKeyChecking=yes"*"BatchMode=yes"*) ;;
 *) exit 3;;
esac
body=$(/bin/cat)
case "$body" in *python-old*) echo pulse-linux; exit 0;; esac
echo sample >> "$HOME/audit"
# Decode only the embedded request to choose which fixture response to issue.
printf '%s' "$body" | "$FIXTURE_PY" -I -B -c '
import base64,json,re,sys,time
code=sys.stdin.read()
req=json.loads(base64.b64decode(re.search(r"b64decode\(\"([^\"]+)",code)[1]))
assert req["checks"]["docker"]
if req["mode"]=="check":
    assert req["verb"]=="http" and req["item"]=="8081" and req["rel"]=="/health"
    print(json.dumps({"Status":200,"Latency":8.2}))
else:
    sample={"Host":{"memory_total_bytes":1000,"memory_used_bytes":100,"cpu_percent":7,"disk_total_bytes":500},
            "Info":{"OS":"Fixture Linux","Cores":2},
            "Listeners":[{"Port":5432,"Bind":"v4","Owner":"postgres"}],
            "DockerChecked":True,"DockerEngine":"rootless",
            "Containers":[{"ID":"abcdef012345","Name":"store-api","State":"running","CPU":3.0,"Ports":[{"Type":"tcp","PrivatePort":80,"PublicPort":8081,"IP":"0.0.0.0"}]}]}
    for i in range(8):
        print(json.dumps(sample),flush=True)
        if req["once"]: break
        time.sleep(0.5)
'
'''


def check_login():
    import sys
    with tempfile.TemporaryDirectory() as tmp:
        home=Path(tmp)
        (home/".ssh").mkdir()
        (home/".ssh"/"config").write_text("Host lab-fixture\n Hostname fixture.invalid\nHost *\n Port 22\n")
        ssh=home/"ssh"
        ssh.write_text(STUB)
        ssh.chmod(0o700)
        env=dict(os.environ,PATH=tmp,HOME=tmp,XDG_CONFIG_HOME=tmp,FIXTURE_PY=sys.executable)
        config=home/"pulsedash"/"servers.json"
        audit=home/"audit"
        with terminal(classic=False,environment=env) as (fd,proc):
            def step(keys,needle):
                os.write(fd,keys)
                wait_for(fd,needle,6)
            wait_for(fd,"lab-fixture")
            assert not audit.exists() and not config.exists()
            size(fd,80,24)
            wait_for(fd,"Connect to a server")
            step(b"\x1b[B\r","Fixture Linux")
            step(b"4","8081→80")
            step(b"6","postgres 127.0.0.1:5432")
            step(b"5","http://127.0.0.1:8081/")
            step(b"\r","Monitor a detected service")
            step(b"/health","/health")
            step(b"\r","http-8081")
            step(b"s","Connect to a server")
            assert "closed" in audit.read_text()
            step(b"n","SSH sign in")
            step(b"my-node\tfixture.invalid\tobserver\t2222","2222")
            step(b"\x14","SSH ready")
            step(b"\x13","Fixture Linux")
            assert config.stat().st_mode & 0o777 == 0o600
            item=json.loads(config.read_text())["servers"][0]
            assert item["ssh"]=="observer@fixture.invalid" and item["port"]==2222
            assert "password" not in item and "passphrase" not in item
            step(b"s","Monitor all saved")
            step(b"e","SSH sign in")
            step(b"\t\x15fail.invalid\x14","SSH unavailable")
            step(b"\x1b","Connect to a server")
            step(b"d","Forget my-node")
            step(b"Y","Saved profile removed")
            assert json.loads(config.read_text())["servers"]==[]
        assert subprocess.check_output([BINARY,"servers"],env=env).decode().count("lab-fixture")==1
        print("PASS   selector, interactive SSH handoff, rootless inventory, API path, database detection, return, test, save, edit, failed login, forget")


if __name__=="__main__":
    check_login()
