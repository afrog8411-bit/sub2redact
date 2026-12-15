"""Opt-in bounded mixed-load test for disposable Windows and Linux gateways."""
import http.client
import threading
import contextlib
import math
import re
import socket
import struct
import os
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


def sample(app):
    if sys.platform == 'linux':
        status = Path(f'/proc/{app.pid}/status').read_bytes()
        rss = {}
        for line in status.splitlines():
            name, _, value = line.partition(b':')
            if name in (b'VmRSS', b'VmHWM'):
                amount, unit = value.split()
                if unit != b'kB' or not amount.isdigit():
                    raise ValueError('invalid gateway RSS')
                rss[name] = round(int(amount) / 1024, 2)
        if len(rss) != 2:
            raise ValueError('missing gateway RSS or peak RSS')
        return dict(current_mib=rss[b'VmRSS'], peak_mib=rss[b'VmHWM'])
    if sys.platform != 'win32':
        raise RuntimeError('gateway memory sampling requires Linux or Windows')
    import ctypes
    from ctypes import wintypes

    class Memory(ctypes.Structure):
        _fields_ = [('cb', wintypes.DWORD), ('faults', wintypes.DWORD),
                    ('peak', ctypes.c_size_t), ('working', ctypes.c_size_t),
                    ('rest', ctypes.c_size_t * 6)]

    mem = Memory()
    mem.cb = ctypes.sizeof(mem)
    if not ctypes.windll.psapi.GetProcessMemoryInfo(wintypes.HANDLE(int(app._handle)), ctypes.byref(mem), mem.cb):
        raise ctypes.WinError()
    return dict(current_mib=round(mem.working / 2**20, 2), peak_mib=round(mem.peak / 2**20, 2))


def probe_redis(conn, check):
    # RESP works with both miniredis and redis-server.
    conn.sendall(b'*1\r\n$4\r\nPING\r\n')
    with conn.makefile('rb') as stream:
        check(stream.readline(7) == b'+PONG\r\n', 'redis ping')


def measure(seconds, app, port, keys, sql, echo, request, check, redis_port, pg_port, pg_cid=None):
    resources = None
    if pg_cid is not None:
        from stack_resources import Resources
        resources = Resources(app, redis_port, pg_cid)
    stopped = threading.Event()
    control = {'samples': 0, 'errors': 0, 'max_interval_ms': 0, 'max_echo_ms': 0}
    def monitor():
        last = time.monotonic()
        while not stopped.wait(.5):
            now = time.monotonic()
            gap = round((now-last)*1000,2)
            last = now
            control['max_interval_ms'] = max(gap,control['max_interval_ms'])
            try:
                with contextlib.closing(http.client.HTTPConnection('127.0.0.1',echo.server_port,timeout=2)) as client:
                    client.request('GET','/fixture-health')
                    resp = client.getresponse()
                    resp.read()
                    check(resp.status==204,'loopback control failed')
                latency = round((time.monotonic()-now)*1000,2)
                control['max_echo_ms'] = max(latency,control['max_echo_ms'])
                control['samples'] += 1
                if gap>2000 or latency>1000:
                    print('control gap_ms',gap,'echo_ms',latency,flush=True)
            except Exception as err:
                control['errors'] += 1
                print('control error',type(err).__name__,flush=True)
    def probe(label):
        report = control[label] = dict(samples=0, errors=0, max_ms=0)
        while not stopped.wait(2):
            begin = time.monotonic()
            try:
                if label == 'gateway':
                    with contextlib.closing(http.client.HTTPConnection('127.0.0.1', port, timeout=2)) as client:
                        client.request('GET', '/health')
                        resp = client.getresponse()
                        resp.read()
                        check(resp.status == 200,'health')
                else:
                    target = redis_port if label == 'redis' else pg_port
                    with socket.create_connection(('127.0.0.1', target), timeout=2) as conn:
                        if label == 'redis':
                            probe_redis(conn, check)
                        else:
                            # Startup negotiation only. No query or authentication data.
                            conn.sendall(struct.pack('!II', 8, 80877103))
                            check(conn.recv(1) in (b'S',b'N'),'pg negotiation')
                elapsed=round((time.monotonic()-begin)*1000,2)
                report['samples']+=1
                report['max_ms']=max(report['max_ms'],elapsed)
                if elapsed>500:
                    print('slow control',label,elapsed,flush=True)
            except Exception as error:
                report['errors']+=1
                print('control failed',label,type(error).__name__,flush=True)
    monitors = [threading.Thread(target=monitor,daemon=True)]
    monitors += [threading.Thread(target=probe,args=(label,),daemon=True) for label in ('gateway','redis','postgres')]
    for thread in monitors:
        thread.start()
    try:
        result = run_workload(seconds,app,port,keys,sql,echo,request,check,resources)
    finally:
        stopped.set()
        for thread in monitors:
            thread.join(4)
        print('loopback control',control,flush=True)
    result['control'] = control
    return result


def run_workload(seconds, app, port, keys, sql, echo, request, check, resources=None):
    check(0 < seconds <= 3600, 'invalid soak duration')
    def usage():
        return int(sql("select count(*) from usage_logs where api_key_id in (select id from api_keys where name in ('smoke','second'))"))
    interval=float(os.environ.get('PRIVACY_SOAK_INTERVAL','1'))
    check(.02<=interval<=2,'invalid request interval')
    initial = usage()
    start = time.monotonic()
    def snapshot():
        current = sample(app)
        if resources is not None:
            resources.record(current)
        return current
    memory = [snapshot()]
    costs = {k: [] for k in (1,4,32,128)}
    stages = {name: {k: [] for k in costs} for name in ('before_mock', 'mock', 'after_mock')}
    echo.timings = {}
    denied = sent = rounds = 0
    def once(i):
        size = (1,4,32,128)[i % 4]
        block = i % 37 == 0
        text = 'API_KEY=sk-'+'Sample12'*5 if block else 'x '*(size*512) + f' stack-smoke-load-{i}@outlook.com'
        t = time.monotonic()
        try:
            result = request(port,'/v1/chat/completions',keys[i%2],text,403 if block else 200)
        except Exception as err:
            try:
                diagnostic_memory = sample(app)
            except (OSError, ValueError):
                diagnostic_memory = 'memory unavailable'
            print('failure',type(err).__name__,'sequence',i,'size',size,'elapsed',round(time.monotonic()-t,2),
                  'mock_calls',len(echo.calls),'app_exit',app.poll(),diagnostic_memory,flush=True)
            try:
                print('usage_rows',usage()-initial,'health',request(port,'/health').get('status'),flush=True)
            except Exception as diagnostic:
                print('diagnostic',type(diagnostic).__name__,flush=True)
            raise
        finish = time.monotonic()
        ms = (finish-t)*1000
        if not block:
            check(result['choices'][0]['message']['content']=='Echo '+text,'wrong soak response')
            arrival, ready = echo.timings.pop(size)
            check(t <= arrival <= ready <= finish, 'inconsistent mock timings')
            for name, value in [('before_mock', arrival-t), ('mock', ready-arrival), ('after_mock', finish-ready)]:
                stages[name][size].append(value*1000)
        return block,size,ms
    print('soak started',seconds,memory[0],flush=True)
    with ThreadPoolExecutor(max_workers=2) as pool:
        while time.monotonic()-start < seconds:
            now = time.monotonic()
            echo.calls.clear()
            expected = 0
            for block,size,ms in pool.map(once, [rounds*2,rounds*2+1]):
                if block:
                    denied += 1
                else:
                    sent += 1
                    expected += 1
                    costs[size].append(ms)
            check(len(echo.calls)==expected,'unexpected attempt count')
            for _,wire,headers in echo.calls:
                check(b'stack-smoke-load-' not in wire and re.search(rb'\{\{EMAIL_[a-z2-7]{8}\}\}', wire) and 'stack-smoke-load-' not in headers,'unmasked load sample')
            rounds += 1
            if rounds%60 == 0:
                memory.append(snapshot())
                print('round',rounds,'forwarded',sent,'denied',denied,memory[-1],flush=True)
            time.sleep(max(0,min(interval-(time.monotonic()-now),seconds-(time.monotonic()-start))))
    duration=time.monotonic()-start
    for _ in range(20):
        rows=usage()-initial
        if rows == sent:
            break
        time.sleep(.25)
    check(rows==sent,'usage mismatch during soak')
    result=dict(seconds=round(duration,2),forwarded=sent,denied=denied,usage=rows,concurrency=2,interval=interval,
                memory=memory+[snapshot()],p95_ms={str(k):round(sorted(v)[math.ceil(len(v)*.95)-1],3) for k,v in costs.items() if v})
    if resources is not None:
        result['resources'] = resources.report
    result['stage_p95_ms'] = {
        name: {str(k): round(sorted(v)[math.ceil(len(v)*.95)-1], 3) for k, v in group.items() if v}
        for name, group in stages.items()}
    print('soak completed',result,flush=True)
    return result
