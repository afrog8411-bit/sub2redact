"""Start a private Redis inside WSL. Only prints its port and marker check results."""
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time


def main():
    server = Path(sys.argv[1]).resolve(strict=True)
    policy = sys.argv[2] if len(sys.argv) > 2 else 'always'
    if policy not in ('always', 'everysec'):
        raise ValueError('Invalid Redis persistence policy')
    if server.name != 'redis-server':
        raise ValueError('Pass the full path to redis-server')
    with tempfile.TemporaryDirectory(prefix='sub2redact-test-') as temp:
        directory = Path(temp)
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            port = listener.getsockname()[1]
        command = [server, '--bind', '127.0.0.1', '--port', str(port), '--dir', temp,
                   '--appendonly', 'yes', '--appendfsync', policy, '--rdbcompression', 'no',
                   '--save', '', '--auto-aof-rewrite-percentage', '0']
        with subprocess.Popen(command, stdout=subprocess.DEVNULL, stdin=subprocess.DEVNULL) as process:
            try:
                def cli(*args):
                    return subprocess.check_output([server.with_name('redis-cli'), '-p', str(port), *args],
                                                   stderr=subprocess.DEVNULL, timeout=10).strip()
                for _ in range(100):
                    if process.poll() is not None:
                        raise RuntimeError('temporary Redis exited')
                    try:
                        if cli('PING') == b'PONG':
                            break
                    except subprocess.CalledProcessError:
                        pass
                    time.sleep(.1)
                else:
                    raise RuntimeError('temporary Redis startup timeout')
                print(port, flush=True)
                for marker in sys.stdin.buffer:
                    value = marker.strip()
                    if cli('SAVE') != b'OK' or int(cli('DBSIZE')) < 1:
                        raise RuntimeError('empty or unavailable Redis snapshot')
                    aof = list(directory.glob('appendonlydir/*.incr.aof'))
                    paths = [directory / 'dump.rdb', *aof]
                    ok = value and aof and all(p.stat().st_size and value not in p.read_bytes() for p in paths)
                    print('true' if ok else 'false', flush=True)
            finally:
                process.terminate()
                process.wait(timeout=10)


if __name__ == '__main__':
    main()
