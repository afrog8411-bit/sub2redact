"""Linux disposable stack only. PostgreSQL memory.current includes page cache."""
import math
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import time


def pg_group(cid):
    if not re.fullmatch('[0-9a-f]{12,64}', cid):
        raise ValueError('expected disposable PostgreSQL container ID')
    output = subprocess.check_output(
        ['docker', 'inspect', '--type', 'container', '--format', '{{.Id}} {{.State.Pid}}', cid],
        text=True, timeout=5)
    full, pid = output.split()
    if not full.startswith(cid) or int(pid) <= 0:
        raise RuntimeError('disposable PostgreSQL container not running or ID mismatch')
    membership = Path(f'/proc/{pid}/cgroup').read_text()
    for line in membership.splitlines():
        if line.startswith('0::/'):
            relative = Path(line[4:])
            if (relative.is_absolute() or '..' in relative.parts or
                    relative.name not in (full, f'docker-{full}.scope')):
                break
            return int(pid), Path('/sys/fs/cgroup') / relative
    raise RuntimeError('PostgreSQL cgroup v2 ID mismatch; check Docker host PID and cgroup namespaces')


def gateway_cpu(stat, ticks):
    # comm can include spaces and closing parentheses. The next field is #3.
    fields = stat.rsplit(b') ', 1)[1].split()
    return (int(fields[11]) + int(fields[12])) / ticks


def redis_usage(port):
    with socket.create_connection(('127.0.0.1', port), timeout=1) as conn:
        conn.sendall(b'*1\r\n$4\r\nINFO\r\n')
        with conn.makefile('rb') as stream:
            header = stream.readline(64)
            if not header.startswith(b'$') or not 0 < int(header[1:]) <= 2**20:
                raise ValueError('Redis INFO expected a bounded RESP bulk string')
            size = int(header[1:])
            body = stream.read(size)
            if len(body) != size or stream.read(2) != b'\r\n':
                raise ValueError('truncated Redis INFO')
    data = dict(line.split(b':', 1) for line in body.splitlines() if b':' in line)
    return (int(data[b'used_memory_rss']) / 2**20,
            float(data[b'used_cpu_user']) + float(data[b'used_cpu_sys']))


class Resources:
    def __init__(self, app, redis_port, pg_cid):
        if sys.platform != 'linux':
            raise RuntimeError('disposable container resource sampling requires Linux')
        pg_pid, self.group = pg_group(pg_cid)
        self.stat = Path(f'/proc/{app.pid}/stat')
        self.ticks = os.sysconf('SC_CLK_TCK')
        self.port = redis_port
        mem = re.search(r'^MemTotal:\s+(\d+) kB$', Path('/proc/meminfo').read_text(), re.M)
        if not mem:
            raise ValueError('missing Linux MemTotal in kB')
        self.report = dict(mem_total_mib=int(mem[1]) / 1024, samples=[], affinity={
            name: sorted(os.sched_getaffinity(pid))
            for name, pid in [('runner', 0), ('gateway', app.pid), ('postgres', pg_pid)]})
        self.previous = None

    def record(self, memory):
        now = time.monotonic()
        stage = 'gateway proc stat'
        try:
            gateway = memory['current_mib'], gateway_cpu(self.stat.read_bytes(), self.ticks)
            stage = 'PostgreSQL cgroup v2'
            cpu = dict(line.split() for line in (self.group / 'cpu.stat').read_text().splitlines())
            postgres = (int((self.group / 'memory.current').read_text()) / 2**20,
                        int(cpu['usage_usec']) / 1e6)
            stage = 'loopback Redis INFO'
            redis = redis_usage(self.port)
        except (OSError, KeyError, ValueError, IndexError) as err:
            raise RuntimeError(f'{stage} sampling failed: {err}') from err
        values = dict(gateway=gateway, postgres=postgres, redis=redis)
        values['total'] = tuple(map(sum, zip(*values.values())))
        if self.previous is None:
            self.started = now
            self.baseline = values
        row = dict(elapsed_s=round(now-self.started, 6))
        for name, (mib, seconds) in values.items():
            if not math.isfinite(seconds) or seconds < 0 or mib < 0:
                raise ValueError(f'invalid {name} resource counters')
            pct = None
            if self.previous is not None:
                delta = seconds - self.previous[name][1]
                if delta < 0:
                    raise ValueError(f'{name} CPU counter decreased')
                pct = round(delta * 100 / (now-self.last), 3)
            row[name] = dict(memory_mib=round(mib, 3), cpu_s=round(seconds, 6),
                             cpu_delta_s=round(seconds-self.baseline[name][1], 6), cpu_pct=pct)
        self.previous, self.last = values, now
        self.report['samples'].append(row)
