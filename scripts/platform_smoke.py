"""Exercise the real client with only a temporary ssh executable on PATH.

The Unix script can run directly against this Mac. Windows replies are fixture
data. If pwsh is available, also parse and exercise the Windows program.
"""
import base64
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile

from classic_smoke import BINARY, terminal, wait_for


STUB = r'''import sys,os,json,base64,subprocess,re,time
args=sys.argv
if "-O" in args:
    assert "exit" in args
    sys.exit(0)
hosts=("mac.invalid","powershell.invalid","cmd.invalid","bad.invalid","unknown.invalid")
host=next(x for x in hosts if x in args)
win=host in ("cmd.invalid","powershell.invalid")
with open(os.environ["TRACE"],"a") as f:
    f.write(host+" "+args[-1]+"\n")
if "-oControlMaster=yes" in args:
    assert "-oStrictHostKeyChecking=ask" in args
    ctl=next(x.split("=",1)[1] for x in args if x.startswith("-oControlPath="))
    open(ctl,"w").close()
else:
    assert "-oStrictHostKeyChecking=yes" in args and "-oBatchMode=yes" in args
if args[-1].startswith("echo PulseDash-"):
    if host=="unknown.invalid":print("login banner")
    elif host=="cmd.invalid":print("PulseDash-Windows_NT-$env:OS")
    elif host=="powershell.invalid":print("PulseDash-%OS%-Windows_NT")
    else:print("PulseDash-%OS%-:OS")
    sys.exit(0)
script=sys.stdin.read()
if not win:
    assert args[-5:]==["python3","-I","-B","-u","-"]
    if host=="bad.invalid":
        print("unsupported")
        sys.exit(0)
    if "python-old" not in script:
        cfg=json.loads(base64.b64decode(re.search(r'b64decode\("([^"]+)',script)[1]))
        assert cfg["root"]==os.environ["HOME"] and not cfg["checks"]["docker"]
    # Replay the collector against local Mac counters with no enabled endpoints.
    sys.exit(subprocess.run([sys.executable,"-I","-B","-u","-"],input=script,text=True).returncode)
assert args[-6:]==["powershell.exe","-NoLogo","-NoProfile","-NonInteractive","-Command","-"]
if "pulse-windows" in script:
    print("pulse-windows")
    sys.exit(0)
assert "[Console]::Out.WriteLine" in script and "__PROFILE__" not in script
assert script.rstrip().endswith("}") and script.endswith("\n\n")
req=json.loads(base64.b64decode(re.search(r"FromBase64String\('([^']+)'",script)[1]))
assert req["root"] in ("/","D:\\Shared Files")
if req["mode"]=="check":
    assert req["verb"]=="http" and req["item"]=="8787" and req["rel"]=="/health"
    print('{"Status":204,"Latency":4.75}')
    sys.exit(0)
if req["mode"]=="files":
    assert req["rel"]=="Folder A"
    print(json.dumps({"Entries":[{"Name":"server.log","Size":900}]}))
    sys.exit(0)
assert req["mode"]=="sample"
payload={"Platform":"windows","Host":{"cpu_percent":3.1,"memory_total_bytes":6400000,"memory_used_bytes":2400000,
         "disk_total_bytes":20000000,"disk_used_bytes":5000000,"uptime_seconds":3456},
         "Info":{"OS":"Windows Fixture","Cores":4,"Connections":10,
                 "Services":[{"Name":"W32Time","State":"active"}],"Processes":[{"Name":"dotnet","PID":404,"CPU":2,"Memory":360000}]},
         "Baseline":[{"Name":"Ethernet 2","Up":True,"Index":2,"Primary":True,"RX":2000,"TX":8000}],
         "Links":[{"Name":"Ethernet 2","Up":True,"Index":2,"Primary":True,"RX":62000,"TX":20000}],"Elapsed":0.75,
         "Dir":{"Entries":[{"Name":"Folder A","Directory":True,"Mode":"Directory"}]},
         "DockerChecked":True,"DockerEngine":"desktop","Containers":[{"Name":"files-api","ID":"0123456789ab",
            "State":"running","Service":"nginx","CPU":8.0,"Ports":[{"PrivatePort":80,"PublicPort":8787,"IP":"0.0.0.0","Type":"tcp"}]}],
         "Listeners":[{"Port":3306,"Bind":"v4","Owner":"mysqld"}]}
for _ in range(12):
    print(json.dumps(payload),flush=True)
    if req["once"]: break
    time.sleep(0.5)
'''

def shell_test():
    pwsh=shutil.which("pwsh")
    if not pwsh:
        print("INFO   PowerShell unavailable locally; Windows tested with simulated responses only")
        return
    path=Path(__file__).resolve().parents[1]/"internal"/"dashboard"/"probe.ps1"
    body=path.read_text().rstrip("\r\n")+"\n\n"
    for mode in ("files","extra"):
        cfg={"mode":mode,"rel":"..","root":"//invalid","checks":{"auto":False}}
        source=body.replace("__PROFILE__",base64.b64encode(json.dumps(cfg).encode()).decode())
        cmd=[pwsh,"-NoLogo","-NoProfile","-NonInteractive","-Command","-"]
        env=dict(os.environ,TERM="dumb",POWERSHELL_TELEMETRY_OPTOUT="1")
        if mode=="extra" and sys.platform!="win32":
            continue
        out=subprocess.check_output(cmd,input=source,text=True,timeout=15,env=env)
        assert json.loads(out).get("Problem" if mode=="files" else "Info")
    print("PASS   PowerShell collector parsing, transport and path rejection")


def check_all():
    with tempfile.TemporaryDirectory() as d:
        root=Path(d)
        (root/"fixture.py").write_text(STUB)
        ssh=root/"ssh"
        ssh.write_text('#!/bin/sh\nexec "$TEST_PY" -I -B "$HOME/fixture.py" "$@"\n')
        ssh.chmod(0o700)
        (root/".ssh").mkdir()
        (root/".ssh/config").write_text("Host powershell.invalid\n")
        trace=root/"trace"
        env=dict(os.environ,HOME=d,XDG_CONFIG_HOME=d,PATH=d,TEST_PY=sys.executable,TRACE=str(trace))
        hosts=[{"name":"cmd","ssh":"cmd.invalid","directory":"D:\\Shared Files"},
               {"name":"ps","ssh":"powershell.invalid"},
               {"name":"pinned","ssh":"cmd.invalid","platform":"windows"},
               {"name":"broken","ssh":"bad.invalid"},
               {"name":"banner","ssh":"unknown.invalid"}]
        if platform.system()=="Darwin":
            hosts.append({"name":"mac","ssh":"mac.invalid","directory":d,"discovery":"off"})
        path=root/"mixed.json"
        path.write_text(json.dumps({"hosts":hosts}))
        def run(*args):
            return subprocess.check_output([BINARY,*args],env=env,text=True,timeout=20)
        assert "Valid" in run("validate","--fleet",path)
        assert not trace.exists()
        rows={r["name"]:r for r in json.loads(run("--fleet",path,"--json"))["hosts"]}
        assert "problem" in rows["broken"] and "problem" in rows["banner"]
        for name in ("cmd","ps","pinned"):
            result=rows[name]
            assert result["platform"]=="windows" and "problem" not in result, result
            assert result["interface"]=="Ethernet 2" and result["rx_mbps"]>0, result
            assert {s["port"] for s in result["suggestions"]}=={3306,8787}
        if "mac" in rows:
            mac=rows["mac"]
            assert mac["platform"]=="darwin" and "problem" not in mac,mac
            assert mac["frame"]["Readings"][0]["host"]["memory_total_bytes"]>0
            print("PASS   real Mac counters through the isolated SSH transport")
        with terminal(classic=False,environment=env) as (fd,proc):
            def step(k,want):
                os.write(fd,k)
                wait_for(fd,want,6)
            wait_for(fd,"powershell.invalid")
            step(b"\x1b[Bt","SSH ready · Windows")
            step(b"\r","Windows Fixture")
            step(b"4","8787→80")
            step(b"6","mysql 127.0.0.1:3306")
            step(b"9","Folder A")
            step(b"\r","server.log")
            step(b"5","http://127.0.0.1:8787/")
            step(b"\r","Monitor a detected service")
            step(b"/health","/health")
            step(b"\r","http-8787")
            step(b"s","Connect to a server")
        assert not (root/"pulsedash/servers.json").exists()
        print("PASS   OS routing, mixed fleet, Windows paths, Docker, API, DB, login and failed preflight")


if __name__=="__main__":
    check_all()
    shell_test()
