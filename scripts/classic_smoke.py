"""Exercise the compiled executable inside a private pseudo-terminal, offline."""
import fcntl
import json
import sys
import os
from pathlib import Path
import pty
import select
import signal
import struct
import subprocess
import tempfile
import termios
import time
from contextlib import contextmanager

BINARY = Path(__file__).resolve().parents[1] / "pulse"


def size(fd, width, height):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", height, width, 0, 0))


def wait_for(fd, needle, limit=4):
    end = time.monotonic() + limit
    seen = bytearray()
    while time.monotonic() < end:
        if select.select([fd], [], [], 0.05)[0]:
            seen.extend(os.read(fd, 32768))
        if needle.encode() in seen:
            return seen
    raise AssertionError(f"missing {needle!r} in {seen[-400:]!r}")


@contextmanager
def terminal(*args, classic=True, environment=None):
    master, slave = pty.openpty()
    size(slave, *((92, 28) if classic else (132, 36)))
    before = termios.tcgetattr(slave)
    env = dict(environment if environment is not None else os.environ, TERM="xterm-256color", NO_COLOR="1")
    with subprocess.Popen(
        [BINARY, *(["classic"] if classic else []), *args], stdin=slave, stdout=slave, stderr=slave, env=env
    ) as process:
        try:
            yield master, process
            os.write(master, b"q")
            # A large redraw can be waiting for room in the PTY output buffer.
            end = time.monotonic()+3
            while process.poll() is None and time.monotonic()<end:
                if select.select([master], [], [], 0.05)[0]:
                    os.read(master, 65536)
            assert process.wait(timeout=1) == 0
            # Darwin sets PENDIN when canonical mode is restored. Polling
            # the input queue lets the kernel finish that transition.
            select.select([slave], [], [], 0.01)
            assert before == termios.tcgetattr(slave), "terminal state changed after exit"
        finally:
            if process.poll() is None:
                process.terminate()
            os.close(master)
            os.close(slave)


def main():
    with terminal("demo") as (fd, proc):
        wait_for(fd, "HTTP 504")
        os.write(fd, b"7")
        wait_for(fd, "Linked services")
        os.write(fd, b"\r")
        wait_for(fd, "System Rewind")
        os.write(fd, b"\x1b[D")
        wait_for(fd, "cursor")
        os.write(fd, b"l6/lock\r")
        wait_for(fd, "waiting for locks")
        size(fd, 42, 12)
        proc.send_signal(signal.SIGWINCH)
        wait_for(fd, "resize")
        size(fd, 80, 24)
        proc.send_signal(signal.SIGWINCH)
        wait_for(fd, "PULSECLI")
    print("PASS   demo, navigation, incident jump, search, rewind, resize, terminal reset")

    if sys.platform == "darwin":
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "lab.pulse"
            with terminal("lab", "--record", str(path)) as (fd, proc):
                wait_for(fd, "storefront → catalog → storage")
                os.write(fd, b"g")
                wait_for(fd, "Dependency map")
                os.write(fd, b"3")
                wait_for(fd, "PulseCLI lacks access")
                os.write(fd, b"7")
                wait_for(fd, "cleared after")
                os.write(fd, b"\r")
                wait_for(fd, "System Rewind")
            def inspect(command):
                return json.loads(subprocess.check_output([BINARY, "classic", command, path, "--json"]))
            assert inspect("history")[0]["incidents"] == 1
            members = next(s for s in inspect("report")["services"] if s["name"] == "members")
            assert members["restricted"] == 6 and members["down"] == 0
            assert inspect("replay")["incidents"][0]["inspect_path"] == ["storefront", "catalog", "storage"]
            with terminal("replay", str(path)) as (fd, proc):
                wait_for(fd, "REPLAY")
                os.write(fd, b"7")
                wait_for(fd, "CLEARED")
                os.write(fd, b"\r")
                wait_for(fd, "System Rewind")
        print("PASS   HTTP lab, dependency map, 403, record, report, replay and jump")

    with tempfile.TemporaryDirectory() as folder:
        files = [Path(folder) / "api.log", Path(folder) / "worker.log"]
        for path in files:
            path.touch()
        with terminal("logs", "--log", f"api={files[0]}", "--log", f"job={files[1]}") as (fd, _):
            wait_for(fd, "Following new log entries")
            files[0].write_text('{"level":"error","message":"example failure"}\n')
            wait_for(fd, "example failure")
            os.write(fd, b" ")
            wait_for(fd, "Ⅱ")
            files[1].write_text("warn password=fake-value\nworker still running\n")
            time.sleep(1.2)
            os.write(fd, b"l")
            seen = wait_for(fd, "sensitive or SQL content hidden")
            assert b"worker still running" in seen
            assert b"fake-value" not in seen
    print("PASS   live local file streams, pause, continued capture, redaction and resume")


if __name__ == "__main__":
    main()
