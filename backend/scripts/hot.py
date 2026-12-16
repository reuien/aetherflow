"""Rebuild on local source changes and keep serving after a failed build."""

import signal
import subprocess
import sys
import time
from pathlib import Path


def snapshot():
    paths = [Path("go.mod"), Path("go.sum"), Path("config/aetherflow.local.yaml")]
    for folder in ("cmd", "internal"):
        paths.extend(Path(folder).rglob("*.go"))
    files = {}
    for path in paths:
        try:
            files[path] = path.stat().st_mtime_ns
        except FileNotFoundError:
            continue
    return files


def stop(server):
    if server is None or server.poll() is not None:
        return
    server.terminate()
    try:
        server.wait(timeout=10)
    except subprocess.TimeoutExpired:
        server.kill()
        server.wait()


def main(make, binary):
    server = None
    previous = None
    try:
        while True:
            current = snapshot()
            if current != previous:
                previous = current
                if subprocess.run([make, "build"]).returncode == 0:
                    stop(server)
                    server = subprocess.Popen([binary], start_new_session=True)
                else:
                    print("编译失败，等待下一次文件修改。", flush=True)
            if server is not None and server.poll() is not None:
                print("服务已退出，等待文件修改后重新启动。", flush=True)
                server = None
            time.sleep(0.7)
    except KeyboardInterrupt:
        pass
    finally:
        stop(server)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    main(*sys.argv[1:])
