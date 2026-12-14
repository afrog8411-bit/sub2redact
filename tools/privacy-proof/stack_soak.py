"""Opt-in bounded mixed-load test for the disposable Windows gateway only."""
import ctypes
import math
import os
import time
from concurrent.futures import ThreadPoolExecutor
from ctypes import wintypes


class Memory(ctypes.Structure):
    _fields_ = [('cb', wintypes.DWORD), ('faults', wintypes.DWORD),
                ('peak', ctypes.c_size_t), ('working', ctypes.c_size_t),
                ('rest', ctypes.c_size_t * 6)]


def sample(app):
    mem = Memory()
    mem.cb = ctypes.sizeof(mem)
    if not ctypes.windll.psapi.GetProcessMemoryInfo(wintypes.HANDLE(int(app._handle)), ctypes.byref(mem), mem.cb):
        raise ctypes.WinError()
    return dict(current_mib=round(mem.working / 2**20, 2), peak_mib=round(mem.peak / 2**20, 2))


def measure(seconds, app, port, keys, sql, echo, request, check):
    check(0 < seconds <= 3600, 'invalid soak duration')
    def usage():
        return int(sql("select count(*) from usage_logs where api_key_id in (select id from api_keys where name in ('smoke','second'))"))
    interval=float(os.environ.get('PRIVACY_SOAK_INTERVAL','1'))
    check(.02<=interval<=2,'invalid request interval')
    initial = usage()
    start = time.monotonic()
    memory = [sample(app)]
    costs = {k: [] for k in (1,4,32,128)}
    denied = sent = rounds = 0
    def once(i):
        size = (1,4,32,128)[i % 4]
        block = i % 37 == 0
        text = 'API_KEY=sk-'+'Sample12'*5 if block else 'x '*(size*512) + f' stack-smoke-load-{i}@outlook.com'
        t = time.monotonic()
        try:
            result = request(port,'/v1/chat/completions',keys[i%2],text,403 if block else 200)
        except Exception as err:
            print('failure',type(err).__name__,'sequence',i,'size',size,'elapsed',round(time.monotonic()-t,2),
                  'mock_calls',len(echo.calls),'app_exit',app.poll(),sample(app),flush=True)
            try:
                print('usage_rows',usage()-initial,'health',request(port,'/health').get('status'),flush=True)
            except Exception as diagnostic:
                print('diagnostic',type(diagnostic).__name__,flush=True)
            raise
        ms = (time.monotonic()-t)*1000
        if not block:
            check(result['choices'][0]['message']['content']=='Echo '+text,'wrong soak response')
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
                check(b'stack-smoke-load-' not in wire and b'[[SR:' in wire and 'stack-smoke-load-' not in headers,'unmasked load sample')
            rounds += 1
            if rounds%60 == 0:
                memory.append(sample(app))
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
                memory=memory+[sample(app)],p95_ms={str(k):round(sorted(v)[math.ceil(len(v)*.95)-1],3) for k,v in costs.items() if v})
    print('soak completed',result,flush=True)
    return result
