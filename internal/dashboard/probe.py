"""Linux and macOS SSH collector. The Go client pipes this over stdin in isolated mode.
All request parameters are decoded as data. Never run a shell or use sudo.
"""
import base64
import json
import http.client
import os
import re
import shutil
import socket
import ssl
import stat
import subprocess
import sys
import threading
import time

CFG = json.loads(base64.b64decode("__PROFILE__"))
ENV = {"LC_ALL": "C", "PATH": "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"}

if sys.platform=="darwin":
    ENV["PATH"]="/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin:/Applications/Docker.app/Contents/Resources/bin"

def read(path):
    try:
        with open(path, encoding="utf8", errors="replace") as f:
            return f.read(2 ** 20)
    except OSError:
        return ""


def run(*args, timeout=2):
    try:
        p = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                           stderr=subprocess.DEVNULL, timeout=timeout, env=ENV)
        if not p.returncode:
            return p.stdout[:2 ** 20].decode("utf8", "replace")
    except (OSError, subprocess.TimeoutExpired):
        pass
    return None


def listing():
    rel = CFG["rel"]
    out = dict(Rel=rel, Entries=[], More=False)
    fd = None
    try:
        flags = os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW
        fd = os.open(CFG["root"], flags)
        for item in rel.split("/"):
            if item == ".":
                continue
            if item in ("", ".."):
                raise ValueError()
            child = os.open(item, flags, dir_fd=fd)
            os.close(fd)
            fd = child
        with os.scandir(fd) as entries:
            for i, ent in enumerate(entries):
                if i == 256:
                    out["More"] = True
                    break
                try:
                    st = ent.stat(follow_symlinks=False)
                except OSError:
                    continue
                out["Entries"].append(dict(Name=ent.name, Size=st.st_size,
                    Directory=stat.S_ISDIR(st.st_mode), Link=stat.S_ISLNK(st.st_mode),
                    Mode=stat.filemode(st.st_mode)))
    except (OSError, ValueError):
        out["Problem"] = "Directory unavailable"
    finally:
        if fd is not None:
            os.close(fd)
    return out


def net():
    links = []
    routes = [r.split() for r in read("/proc/net/route").splitlines()[1:]]
    primary = next((r[0] for r in routes if len(r) > 2 and r[1] == "00000000"), "")
    for line in read("/proc/net/dev").splitlines()[2:]:
        name, _, data = line.partition(":")
        name, v = name.strip(), data.split()
        if len(v) < 11 or not re.fullmatch(r"[\w.:-]+", name):
            continue
        path = "/sys/class/net/" + name
        links.append(dict(Name=name, Index=int(read(path+"/ifindex").strip() or 0),
             Loopback=name=="lo", Primary=name==primary, Up=read(path+"/operstate").strip() not in ("down","lowerlayerdown"),
             RX=int(v[0]), TX=int(v[8]), InErrors=int(v[2]), OutErrors=int(v[10])))
    return links[:96]


def cpu():
    ticks = list(map(int, read("/proc/stat").splitlines()[0].split()[1:9]))
    return sum(ticks)-ticks[3]-ticks[4], sum(ticks)


def system(prev):
    busy, total = cpu()
    ratio = 100*(busy-prev[0])/(total-prev[1]) if total > prev[1] else -1
    mem = {r[0]: int(r[1])*1024 for r in map(str.split, read("/proc/meminfo").splitlines()) if len(r)>1}
    ram = mem["MemTotal:"]
    disk = shutil.disk_usage("/")
    host = dict(cpu_percent=round(ratio,2), memory_total_bytes=ram,
                memory_used_bytes=ram-mem.get("MemAvailable:",mem["MemFree:"]),
                disk_total_bytes=disk.total, disk_used_bytes=disk.used,
                uptime_seconds=int(float(read("/proc/uptime").split()[0])),
                rx_bytes_per_sec=-1, tx_bytes_per_sec=-1,
                read_bytes_per_sec=-1, write_bytes_per_sec=-1)
    state = (read("/proc/net/tcp")+read("/proc/net/tcp6")).splitlines()
    conns = sum(1 for l in state if len(l.split())>3 and l.split()[3]=="01") if state else -1
    label = re.search(r'^PRETTY_NAME="?([^"\n]+)',read("/etc/os-release"), re.M)
    info = dict(OS=label[1] if label else "Linux",Cores=os.cpu_count() or 1,
                Load="%.2f"%os.getloadavg()[0], Connections=conns)
    temp = read("/sys/class/thermal/thermal_zone0/temp").strip()
    if temp.isdigit():
        info["Temp"] = "%.0f°C"%(int(temp)/1000)
    procs=[]
    for line in (run("ps","-axo","pid=,pcpu=,rss=,comm=","--sort=-pcpu") or "").splitlines()[:48]:
        f=line.split(maxsplit=3)
        if len(f)==4:
            try:
                procs.append(dict(PID=int(f[0]),CPU=float(f[1]),Memory=int(f[2])*1024,Name=f[3][:80]))
            except ValueError:
                continue
    info["Processes"]=procs
    raw=run("systemctl","list-units","--type=service","--all","--no-pager","--plain","--no-legend")
    units={}
    for line in (raw or "").splitlines():
        f=line.split()
        if len(f)>=3 and f[0].endswith(".service"):
            units[f[0][:-8]]=f[2]
    wanted=CFG.get("services") or [k for k,v in units.items() if v=="active"][:12]
    info["Services"]=[dict(Name=k,State=units.get(k[:-8] if k.endswith(".service") else k,"unknown")) for k in wanted]
    return host, info, (busy,total)


def size(value):
    m = re.match(r"([0-9.]+)\s*([KMGT]?)(i?)B",value,re.I)
    if not m:
        return 0
    exp=" KMGT".find(m[2].upper()) if m[2] else 0
    return int(float(m[1])*(1024 if m[3] else 1000)**exp)


def engines():
    uid = os.getuid()
    home = os.path.expanduser("~")
    pref = CFG["checks"].get("engine", "auto")
    choices = [
        ("runtime", os.environ.get("XDG_RUNTIME_DIR", ""), "docker.sock"),
        ("rootless", "/run/user/%d"%uid, "docker.sock"),
        ("desktop", home, ".docker/run/docker.sock"),
        ("desktop-linux", home, ".docker/desktop/docker.sock"),
        ("user", home, ".docker/docker.sock"),
        ("colima", home, ".colima/default/docker.sock"),
        ("system", "/var/run", "docker.sock"),
        ("run", "/run", "docker.sock"),
    ]
    seen = set()
    for tag, base, suffix in choices:
        system = tag in ("system","run")
        if not os.path.isabs(base) or (pref=="system" and not system) or (pref=="user" and system):
            continue
        path = os.path.join(base,suffix)
        key = os.path.realpath(path)
        if key not in seen:
            seen.add(key)
            yield tag,path


def docker_list(path):
    # Local Engine API only. No TCP Docker hosts, context switching or sudo.
    with socket.socket(socket.AF_UNIX,socket.SOCK_STREAM) as sock:
        sock.settimeout(1.8)
        sock.connect(path)
        c = http.client.HTTPConnection("localhost")
        c.sock = sock
        c.request("GET","/containers/json?all=1")
        resp = c.getresponse()
        if resp.status in (401,403):
            raise PermissionError()
        if resp.status!=200:
            raise ValueError("engine")
        items = json.loads(resp.read(4<<20))
        if not isinstance(items,list):
            raise ValueError("inventory")
        return items


def inventory():
    reason = "Docker socket missing · check engine or user"
    empty = None
    selected = CFG["checks"].get("containers") or []
    for tag,path in engines():
        try:
            items = docker_list(path)
        except FileNotFoundError:
            continue
        except PermissionError:
            reason = "Docker access denied · check socket permissions"
            continue
        except ConnectionRefusedError:
            reason = "Docker daemon is not running"
            continue
        except (OSError,ValueError,http.client.HTTPException):
            reason = "Docker API unavailable · check engine access"
            continue
        rows = []
        for item in items:
            if not isinstance(item,dict) or not item.get("Names"):
                continue
            name = str(item["Names"][0]).lstrip("/")
            cid = str(item.get("Id",""))
            if (selected and name not in selected) or not re.fullmatch("[a-f0-9]{12,64}",cid):
                continue
            state = str(item.get("State","unknown"))
            status = str(item.get("Status",""))
            health = "unhealthy" if "(unhealthy)" in status else "healthy" if "(healthy)" in status else "unreported"
            ports = []
            for port in (item.get("Ports") or [])[:64]:
                if isinstance(port,dict) and isinstance(port.get("PrivatePort"),int):
                    ports.append({k:port[k] for k in ("PrivatePort","PublicPort","Type","IP") if k in port})
            image=str(item.get("Image","")).rsplit("/",1)[-1].split(":")[0].split("@")[0]
            if image not in ("postgres","postgresql","mysql","mariadb","timescaledb","nginx","caddy","httpd","traefik","apache","tomcat"):
                image=""
            rows.append(dict(ID=cid,Name=name[:128],State=state,CPU=-1,Memory=0,Health=health,Ports=ports,Service=image))
            if len(rows)>=256:
                break
        if not rows:
            empty = empty or (tag,path,[])
            continue
        return tag,path,rows,""
    if empty:
        return (*empty,"")
    return "","",None,reason


def docker():
    tag,path,rows,reason = inventory()
    result = dict(Containers=rows,DockerChecked=True,DockerEngine=tag,DockerError=reason)
    if not rows:
        return result
    # A missing Docker CLI only affects optional resource statistics.
    ids = [r["ID"] for r in rows if r["State"]=="running"][:16]
    if ids:
        stats=run("docker","--host","unix://"+path,"stats","--no-stream","--format","{{.Name}} {{.CPUPerc}} {{.MemUsage}}",*ids,timeout=5)
        for line in (stats or "").splitlines():
            f=line.split()
            if len(f)>=3:
                for row in rows:
                    if row["Name"]==f[0]:
                        try:
                            row.update(CPU=float(f[1].strip("%")),Memory=size(f[2]))
                        except ValueError:
                            pass
    return result


def listeners():
    # Inventory only this machine's LISTEN sockets. Never probe a port range.
    rows = {}
    def add(port,scope,owner=""):
        if not 0<port<65536 or len(rows)>=256:
            return
        key = (port,scope)
        if key not in rows or owner:
            rows[key]=dict(Port=port,Bind=scope,Owner=owner[:64])
    raw=run("ss","-H","-ltnp")
    for line in (raw or "").splitlines():
        f=line.split()
        if len(f)<5 or f[0]!="LISTEN":
            continue
        addr,_,port=f[3].rpartition(":")
        if not port.isdigit():
            continue
        scope="v4" if addr in ("*","0.0.0.0","127.0.0.1") else "v6" if addr in ("[::]","[::1]") else "bound"
        owner=re.search(r'users:\(\("([^"]+)"',line)
        add(int(port),scope,owner[1] if owner else "")
    available=raw is not None
    for path in ("/proc/net/tcp","/proc/net/tcp6"):
        data=read(path)
        if data:
            available=True
        for line in data.splitlines()[1:]:
            f=line.split()
            if len(f)<4 or f[3]!="0A":
                continue
            ip,_,port=f[1].partition(":")
            scope="v4" if ip in ("00000000","0100007F") else "v6" if ip in ("0"*32,"0"*24+"01000000") else "bound"
            try:
                add(int(port,16),scope)
            except ValueError:
                pass
    return dict(Listeners=list(rows.values()),ListenerIssue="" if available else "Listener information unavailable · check permissions")


def dbcheck(d):
    pg=d["engine"]=="postgres"
    start=time.monotonic()
    out=dict(Name=d["name"],Engine=d["engine"],Ready=False)
    try:
        with socket.create_connection(("::1" if d.get("v6") else "127.0.0.1",d["port"]),timeout=1.5) as s:
            if pg:
                s.sendall(bytes([0,0,0,8,4,210,22,47]))
                out["Ready"]=s.recv(1) in (b"N",b"S")
            else:
                h=s.recv(5,socket.MSG_WAITALL)
                out["Ready"]=len(h)==5 and h[3:]==bytes([0,10])
    except OSError:
        pass
    out["Latency"]=(time.monotonic()-start)*1000
    if out["Ready"] and d.get("user"):
        port=str(d["port"])
        if pg:
            row=run("psql","-X","-w","-At","-F"," ","-h","127.0.0.1","-p",port,"-U",d["user"],"-d",d["database"],
                "-c","SELECT count(*),count(*) FILTER (WHERE state='active'),count(*) FILTER (WHERE wait_event_type='Lock') FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()")
        else:
            row=run("mysql","--no-defaults","--protocol=TCP","--host=127.0.0.1","--port="+port,"--user="+d["user"],"--batch","--skip-column-names",
                "--execute","SELECT COUNT(*),COALESCE(SUM(COMMAND<>'Sleep'),0),COALESCE(SUM(STATE LIKE '%lock%'),0) FROM performance_schema.processlist WHERE ID<>CONNECTION_ID()")
        if row and len(row.split())==3 and all(x.isdigit() for x in row.split()):
            out["Counts"]=list(map(int,row.split()))
    return out


offsets = {}
def logs():
    out=[]
    for spec in CFG["checks"].get("logs") or []:
        path=spec["path"]
        try:
            fd=os.open(path,os.O_RDONLY|os.O_NONBLOCK|os.O_NOFOLLOW)
            with os.fdopen(fd,"rb") as f:
                st=os.fstat(fd)
                if not stat.S_ISREG(st.st_mode):
                    continue
                inode,pos=offsets.get(path,(st.st_ino,st.st_size))
                if inode!=st.st_ino or pos>st.st_size:
                    pos=0
                # Skip a whole oversized backlog rather than expose a partial line.
                if st.st_size-pos>16384:
                    pos=st.st_size
                f.seek(pos)
                data=f.read(16384)
                end=data.rfind(b"\n")+1
                offsets[path]=(st.st_ino,pos+end)
                for line in data[:end].splitlines()[-12:]:
                    if len(line)<=2048:
                        out.append([spec["name"],line.decode("utf8","replace")])
        except OSError:
            if offsets.get(path)!=(0,0):
                out.append([spec["name"],"Warning: log file unavailable"])
                offsets[path]=(0,0)
    return out[:48]


def ping():
    try:
        p=subprocess.run(["ping","-n","-c","3","-W","1000" if sys.platform=="darwin" else "1",CFG["ping"]],env=ENV,
                         capture_output=True,timeout=6)
        s=p.stdout.decode("ascii","ignore")
        loss=re.search(r"([0-9.]+)% packet loss",s)
        rtt=re.search(r"= [0-9.]+/([0-9.]+)/",s)
        return dict(Loss=loss[1]+"%" if loss else "",RTT=rtt[1]+" ms" if rtt else "")
    except (OSError,subprocess.TimeoutExpired):
        return {}



# macOS uses Mach and the routing table rather than Linux /proc. The record
# layout below is the same 64-bit if_msghdr2 used by the native Mac client.
if sys.platform == "darwin":
    import ctypes as ct
    import struct
    lib = ct.CDLL("/usr/lib/libSystem.B.dylib")
    mach_host = lib.mach_host_self()
    lib.mach_continuous_time.restype = ct.c_uint64
    timebase = (ct.c_uint32 * 2)()
    lib.mach_timebase_info(timebase)
    mac_name = "macOS " + (run("/usr/bin/sw_vers","-productVersion") or "").strip()


def mac_net():
    mib = (ct.c_int * 6)(4, 17, 0, 0, 6, 0)
    n = ct.c_size_t(0)
    if lib.sysctl(mib,6,None,ct.byref(n),None,0) or not 0 < n.value <= 16<<20:
        return []
    buf = ct.create_string_buffer(n.value)
    if lib.sysctl(mib,6,buf,ct.byref(n),None,0):
        return []
    links, pos = [], 0
    raw = buf.raw[:n.value]
    route = re.search(r"interface:\s*(\S+)",run("/sbin/route","-n","get","default") or "")
    while pos+4 <= len(raw) and len(links)<96:
        length,version,kind = struct.unpack_from("<HBB",raw,pos)
        if length<4 or pos+length>len(raw):
            break
        rec = raw[pos:pos+length]
        pos += length
        if version!=5 or kind!=18 or length<168 or rec[161]!=18:
            continue
        flags,idx = struct.unpack_from("<IH",rec,8)
        name = rec[168:168+rec[165]].decode("ascii","ignore")
        if not name or 8+rec[165]>rec[160]:
            continue
        links.append(dict(Name=name,Index=idx,Primary=bool(route and route[1]==name),
                          Up=bool(flags&1 and flags&64),Loopback=bool(flags&8),
                          RX=struct.unpack_from("<Q",rec,96)[0],TX=struct.unpack_from("<Q",rec,104)[0],
                          InErrors=struct.unpack_from("<Q",rec,64)[0],OutErrors=struct.unpack_from("<Q",rec,80)[0]))
    return links


def mac_cpu():
    ticks = (ct.c_uint32 * 4)()
    count = ct.c_uint32(4)
    if lib.host_statistics(mach_host,3,ticks,ct.byref(count)) or count.value!=4:
        return 0,0
    return sum(ticks)-ticks[2],sum(ticks)


def mac_system(prev):
    busy,total = cpu()
    ratio = 100*(busy-prev[0])/(total-prev[1]) if total>prev[1] and busy>=prev[0] and prev[1] else -1
    mem,n = ct.c_uint64(),ct.c_size_t(8)
    if lib.sysctlbyname(b"hw.memsize",ct.byref(mem),ct.byref(n),None,0):
        raise OSError("memory counters unavailable")
    vm = run("/usr/bin/vm_stat") or ""
    fields = dict(re.findall(r"^Pages ([a-z ]+):\s*(\d+)",vm,re.M))
    used = sum(int(fields.get(k,0)) for k in ("active","wired down","occupied by compressor")) * os.sysconf("SC_PAGE_SIZE")
    disk = shutil.disk_usage("/System/Volumes/Data" if os.path.isdir("/System/Volumes/Data") else "/")
    uptime = int(lib.mach_continuous_time()*timebase[0]/max(timebase[1],1)/1e9)
    host = dict(cpu_percent=round(min(100,ratio),2),memory_total_bytes=mem.value,
                memory_used_bytes=min(mem.value,used),disk_total_bytes=disk.total,
                disk_used_bytes=disk.total-disk.free,uptime_seconds=uptime,
                rx_bytes_per_sec=-1,tx_bytes_per_sec=-1,read_bytes_per_sec=-1,write_bytes_per_sec=-1)
    rows = run("/usr/sbin/netstat","-an","-p","tcp")
    info = dict(OS=mac_name,Cores=os.cpu_count() or 1,Load="%.2f"%os.getloadavg()[0],
                Connections=rows.count("ESTABLISHED") if rows else -1)
    procs=[]
    for line in (run("/bin/ps","-axo","pid=,pcpu=,rss=,comm=") or "").splitlines():
        f=line.split(maxsplit=3)
        if len(f)==4:
            try:
                procs.append(dict(PID=int(f[0]),CPU=float(f[1]),Memory=int(f[2])*1024,Name=os.path.basename(f[3])[:80]))
            except ValueError:
                pass
    info["Processes"]=sorted(procs,key=lambda p:-p["CPU"])[:48]
    services={}
    for line in (run("/bin/launchctl","list") or "").splitlines()[1:]:
        f=line.split()
        if len(f)==3:
            services[f[2]]="idle" if f[0]=="-" else "active"
    names=CFG.get("services") or sorted(k for k,v in services.items() if v=="active")[:12]
    info["Services"]=[dict(Name=k,State=services.get(k,"unknown")) for k in names]
    return host,info,(busy,total)


def mac_listeners():
    raw = run("/usr/sbin/lsof","-nP","-iTCP","-sTCP:LISTEN","-Fpcn")
    rows,owner={}, ""
    for line in (raw or "").splitlines():
        if line.startswith("c"):
            owner=line[1:65]
        elif line.startswith("n"):
            addr,_,port=line[1:].rpartition(":")
            if port.isdigit():
                scope="v4" if addr in ("*","0.0.0.0","127.0.0.1") else "v6" if addr in ("[::]","[::1]") else "bound"
                rows[(port,scope)]=dict(Port=int(port),Bind=scope,Owner=owner)
    return dict(Listeners=list(rows.values())[:256],ListenerIssue="" if raw is not None else "Listener information unavailable")


if sys.platform == "darwin":
    cpu,net,system,listeners = mac_cpu,mac_net,mac_system,mac_listeners


def monitor():
    current={}
    def worker(key,fetch,delay):
        while True:
            current[key]=fetch()
            time.sleep(delay)
    cfg=CFG["checks"]
    tasks=[]
    if cfg.get("auto"):
        tasks.append(("Listeners",listeners,10))
    if cfg.get("docker"):
        tasks.append(("Containers",docker,4))
    if cfg.get("databases"):
        tasks.append(("DB",lambda:[dbcheck(d) for d in cfg["databases"]],30))
    if CFG.get("ping"):
        tasks.append(("Ping",ping,20))
    for args in tasks:
        if CFG["once"]:
            current[args[0]]=args[1]()
        else:
            threading.Thread(target=worker,args=args,daemon=True).start()
    previous=cpu()
    initial=net()
    started=time.monotonic()
    time.sleep(.28)
    first=True
    while True:
        start=time.monotonic()
        h,info,previous=system(previous)
        packet=dict(Platform=sys.platform,Host=h,Info=info,Links=net(),Logs=logs())
        if first:
            packet["Baseline"]=initial
            packet["Elapsed"]=time.monotonic()-started
            packet["Dir"]=listing()
            first=False
        for name in list(current):
            data=current.pop(name)
            if name in ("Listeners","Containers"):
                packet.update(data)
            else:
                packet[name]=data
        print(json.dumps(packet),flush=True)
        if CFG["once"] or not sys.stdout:
            break
        time.sleep(max(.1,2-(time.monotonic()-start)))


def check_one():
    # The interactive caller confirms one detected host-local service.
    engine,port,path=CFG["verb"],int(CFG["item"]),CFG["rel"]
    if CFG["kind"] not in ("v4","v6") or not 1<=port<=65535:
        raise ValueError("scope")
    v6=CFG["kind"]=="v6"
    if engine in ("postgres","mysql"):
        return dbcheck(dict(name="check",engine=engine,port=port,v6=v6))
    if engine not in ("http","https") or not re.fullmatch(r"/[!-~]{0,239}",path) or path.startswith("//"):
        raise ValueError("request")
    cls=http.client.HTTPSConnection if engine=="https" else http.client.HTTPConnection
    client=cls("::1" if v6 else "127.0.0.1",port,timeout=4)
    start=time.monotonic()
    result={}
    try:
        client.request("GET",path,headers={"Connection":"close","User-Agent":"PulseDash"})
        result["Status"]=client.getresponse().status
    except ssl.SSLCertVerificationError:
        result["Problem"]="tls"
    except (OSError,http.client.HTTPException):
        result["Problem"]="unavailable"
    finally:
        client.close()
    result["Latency"]=(time.monotonic()-start)*1000
    return result


if __name__=="__main__":
    mode=CFG["mode"]
    if mode=="check":
        print(json.dumps(check_one()))
    elif mode=="files":
        print(json.dumps(listing()))
    elif mode=="sample":
        monitor()
    elif mode=="action":
        verb=CFG["verb"]
        item=CFG["item"]
        if verb not in ("start","stop","restart"):
            sys.exit(1)
        if CFG["kind"]=="docker" and re.fullmatch("[0-9a-f]{12,64}",item):
            path=dict(engines()).get(CFG["checks"].get("active_engine"))
            if not path:
                sys.exit(1)
            args=["docker","--host","unix://"+path,verb,item]
        elif sys.platform=="linux" and CFG["kind"]=="service" and item in CFG["services"] and re.fullmatch("[a-zA-Z0-9][a-zA-Z0-9@_.-]*",item):
            args=["systemctl","--no-ask-password",verb,"--", item if item.endswith(".service") else item+".service"]
        else:
            sys.exit(1)
        if run(*args,timeout=16) is None:
            sys.exit(1)
        print("ok")
    else:
        sys.exit(1)
